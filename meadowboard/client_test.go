package meadowboard_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
	"github.com/meadowboard/sdk-go/meadowboard"
)

const itemJSON = `{
  "item": {
    "id": "0193c9e2-0000-7000-8000-000000000001",
    "project_id": "0193c9e2-0000-7000-8000-000000000002",
    "number": 7,
    "title": "Fix login",
    "status_id": "0193c9e2-0000-7000-8000-000000000003",
    "version": 41,
    "embargo_until": null
  },
  "links": [],
  "attachments": []
}`

func TestGetItemSendsAuthAndDecodes(t *testing.T) {
	var gotPath, gotAuth, gotUA string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotAuth, gotUA = r.URL.Path, r.Header.Get("Authorization"), r.Header.Get("User-Agent")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(itemJSON))
	}))
	defer srv.Close()

	c, err := meadowboard.New(srv.URL+"/v1",
		meadowboard.WithToken("secret-token"),
		meadowboard.WithUserAgent("test-agent/1.0"),
	)
	if err != nil {
		t.Fatal(err)
	}
	id := uuid.MustParse("0193c9e2-0000-7000-8000-000000000001")
	res, err := c.GetItemWithResponse(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if err := meadowboard.CheckResponse(res.HTTPResponse, res.Body); err != nil {
		t.Fatal(err)
	}

	if want := "/v1/items/" + id.String(); gotPath != want {
		t.Errorf("path = %q, want %q", gotPath, want)
	}
	if gotAuth != "Bearer secret-token" {
		t.Errorf("Authorization = %q", gotAuth)
	}
	if gotUA != "test-agent/1.0" {
		t.Errorf("User-Agent = %q", gotUA)
	}
	if res.JSON200 == nil {
		t.Fatal("JSON200 is nil")
	}
	if res.JSON200.Item.Title != "Fix login" || res.JSON200.Item.Version != 41 || !res.JSON200.Item.EmbargoUntil.IsNull() {
		t.Errorf("decoded item = %+v", *res.JSON200)
	}
}

func TestDefaultsWithoutToken(t *testing.T) {
	var gotAuth, gotUA string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth, gotUA = r.Header.Get("Authorization"), r.Header.Get("User-Agent")
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	c, err := meadowboard.New(srv.URL + "/v1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.UninstallAppWithResponse(context.Background(), uuid.MustParse("0193c9e2-0000-7000-8000-0000000000e1")); err != nil {
		t.Fatal(err)
	}
	if gotAuth != "" {
		t.Errorf("Authorization = %q, want none", gotAuth)
	}
	if gotUA != meadowboard.DefaultUserAgent {
		t.Errorf("User-Agent = %q, want %q", gotUA, meadowboard.DefaultUserAgent)
	}
}

func TestTokenSourceErrorStopsRequest(t *testing.T) {
	called := false
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true }))
	defer srv.Close()

	boom := errors.New("boom")
	c, err := meadowboard.New(srv.URL+"/v1", meadowboard.WithTokenSource(
		meadowboard.TokenSourceFunc(func(context.Context) (string, error) { return "", boom }),
	))
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.GetMeWithResponse(context.Background())
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want wrapping %v", err, boom)
	}
	if called {
		t.Error("request was sent despite the token error")
	}
}

func TestNewRequiresBaseURL(t *testing.T) {
	if _, err := meadowboard.New(""); err == nil {
		t.Fatal("want error for empty base URL")
	}
}
