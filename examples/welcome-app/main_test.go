package main

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/meadowboard/sdk-go/meadowboard"
	"github.com/meadowboard/sdk-go/webhooks"
)

const (
	itemID     = "0193c9e2-0000-7000-8000-000000000011"
	goneItemID = "0193c9e2-0000-7000-8000-000000000012"
)

var secret = "whsec_" + base64.StdEncoding.EncodeToString([]byte("a test signing secret, 32 bytes!"))

// sign signs a delivery as the server does (specs/webhooks.md).
func sign(t *testing.T, req *http.Request, id string, body []byte) {
	t.Helper()
	key, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(secret, "whsec_"))
	if err != nil {
		t.Fatal(err)
	}
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	mac := hmac.New(sha256.New, key)
	fmt.Fprintf(mac, "%s.%s.%s", id, ts, body)
	req.Header.Set("webhook-id", id)
	req.Header.Set("webhook-timestamp", ts)
	req.Header.Set("webhook-signature", "v1,"+base64.StdEncoding.EncodeToString(mac.Sum(nil)))
}

func delivery(id, item string) []byte {
	return []byte(`{"seq":1,"id":"` + id + `","type":"item.created","schema_version":1,` +
		`"workspace_id":"0193c9e2-0000-7000-8000-0000000000ff","occurred_at":"2026-12-02T17:50:00Z",` +
		`"actor":{"id":"0193c9e2-0000-7000-8000-0000000000a1","kind":"human"},` +
		`"subject":{"kind":"item","id":"` + item + `"},` +
		`"payload":{"item":{"id":"` + item + `","number":7,"title":"Whatever the webhook says"}}}`)
}

func TestWelcomeApp(t *testing.T) {
	var (
		mu       sync.Mutex
		comments []map[string]any
	)
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/items/" + itemID:
			_, _ = w.Write([]byte(`{"item":{"id":"` + itemID + `","number":7,"title":"App crashes on login","version":1},"attachments":[],"links":[]}`))
		case "/v1/items/" + goneItemID:
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"status":404,"reason_key":"item.not_found"}`))
		case "/v1/mutations":
			var m map[string]any
			_ = json.NewDecoder(r.Body).Decode(&m)
			mu.Lock()
			comments = append(comments, m)
			mu.Unlock()
			_, _ = w.Write([]byte(`{"status":"applied","seq":2}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer api.Close()
	client, err := meadowboard.New(api.URL + "/v1")
	if err != nil {
		t.Fatal(err)
	}
	verifier, err := webhooks.NewVerifier(secret)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	a := &app{baseURL: "https://welcome.example.com", verifier: verifier, client: client, log: log.New(&out, "", 0)}
	srv := httptest.NewServer(a.routes())
	defer srv.Close()

	t.Run("serves its manifest and catalogue", func(t *testing.T) {
		var m map[string]any
		get(t, srv.URL+"/manifest.json", &m)
		if m["id"] != "com.example.welcome" || m["base_url"] != "https://welcome.example.com" {
			t.Errorf("manifest = %v", m)
		}
		var cat map[string]string
		get(t, srv.URL+"/locales/en.json", &cat)
		if cat["app.name"] == "" || cat["comment.welcome"] == "" {
			t.Errorf("catalogue = %v", cat)
		}
	})

	post := func(body []byte, signed bool, id string) int {
		req, _ := http.NewRequest(http.MethodPost, srv.URL+"/hooks/meadowboard", bytes.NewReader(body))
		if signed {
			sign(t, req, id, body)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		return res.StatusCode
	}

	t.Run("refuses an unsigned delivery", func(t *testing.T) {
		if code := post(delivery("0193c9e2-0000-7000-8000-000000000001", itemID), false, ""); code != http.StatusUnauthorized {
			t.Errorf("status = %d", code)
		}
	})

	t.Run("comments once on a new item, even when the delivery is retried", func(t *testing.T) {
		id := "0193c9e2-0000-7000-8000-000000000002"
		for range 2 {
			if code := post(delivery(id, itemID), true, id); code != http.StatusNoContent {
				t.Fatalf("status = %d", code)
			}
		}
		mu.Lock()
		defer mu.Unlock()
		if len(comments) != 1 {
			t.Fatalf("got %d mutations, want 1", len(comments))
		}
		args := comments[0]["args"].(map[string]any)
		if comments[0]["name"] != "addComment" || args["item_id"] != itemID || !strings.HasPrefix(args["body_md"].(string), "Thanks") {
			t.Errorf("mutation = %v", comments[0])
		}
		if got := out.String(); got != "#7 App crashes on login: applied\n" {
			t.Errorf("log = %q (the title must come from the API, not the webhook)", got)
		}
	})

	t.Run("skips an item it can no longer see", func(t *testing.T) {
		id := "0193c9e2-0000-7000-8000-000000000003"
		if code := post(delivery(id, goneItemID), true, id); code != http.StatusNoContent {
			t.Fatalf("status = %d", code)
		}
		mu.Lock()
		defer mu.Unlock()
		if len(comments) != 1 {
			t.Errorf("got %d mutations, want 1", len(comments))
		}
	})
}

func get(t *testing.T, url string, v any) {
	t.Helper()
	res, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	b, _ := io.ReadAll(res.Body)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("GET %s: %d", url, res.StatusCode)
	}
	if err := json.Unmarshal(b, v); err != nil {
		t.Fatal(err)
	}
}
