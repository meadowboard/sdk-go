package mutations

import (
	"context"
	"slices"
	"testing"

	"github.com/google/uuid"
	"github.com/meadowboard/sdk-go/meadowboard/gen"
	"github.com/oapi-codegen/nullable"
)

var (
	itemID  = uuid.MustParse("0193c9e2-0000-7000-8000-000000000001")
	cycleID = uuid.MustParse("0193c9e2-0000-7000-8000-000000000002")
)

func TestTypedHelperBuildsTheEnvelope(t *testing.T) {
	c, got := server(t, nil, `{"status":"applied","seq":7}`)
	id := uuid.Must(uuid.NewV7())

	res, err := SetStatus(context.Background(), c,
		gen.SetStatusArgs{ItemId: itemID, StatusId: cycleID},
		WithBaseItemVersion(3), WithClientMutationID(id))
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != Applied {
		t.Errorf("status = %s", res.Status)
	}
	m := (*got)[0]
	if m.Name != NameSetStatus || m.Version != Catalog[NameSetStatus].Version {
		t.Errorf("name/version = %s/%d", m.Name, m.Version)
	}
	if m.ClientMutationID != id.String() || m.Base["item_version"] != float64(3) {
		t.Errorf("envelope = %+v", m)
	}
	if m.Args["item_id"] != itemID.String() || m.Args["status_id"] != cycleID.String() {
		t.Errorf("args = %v", m.Args)
	}
}

func TestNullableFields(t *testing.T) {
	title := "Renamed"
	tests := []struct {
		name   string
		fields func() gen.UpdateItemFieldsArgs
		want   map[string]any
	}{
		{
			name: "unset fields are omitted, not cleared",
			fields: func() gen.UpdateItemFieldsArgs {
				a := gen.UpdateItemFieldsArgs{ItemId: itemID}
				a.Fields.Title = &title
				return a
			},
			want: map[string]any{"title": "Renamed"},
		},
		{
			name: "explicit null clears",
			fields: func() gen.UpdateItemFieldsArgs {
				a := gen.UpdateItemFieldsArgs{ItemId: itemID}
				a.Fields.CycleId = nullable.NewNullNullable[uuid.UUID]()
				return a
			},
			want: map[string]any{"cycle_id": nil},
		},
		{
			name: "value sets",
			fields: func() gen.UpdateItemFieldsArgs {
				a := gen.UpdateItemFieldsArgs{ItemId: itemID}
				a.Fields.CycleId = nullable.NewNullableWithValue(cycleID)
				return a
			},
			want: map[string]any{"cycle_id": cycleID.String()},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, got := server(t, nil, `{"status":"applied"}`)
			if _, err := UpdateItemFields(context.Background(), c, tt.fields()); err != nil {
				t.Fatal(err)
			}
			fields, _ := (*got)[0].Args["fields"].(map[string]any)
			if len(fields) != len(tt.want) {
				t.Fatalf("fields = %v, want %v", fields, tt.want)
			}
			for k, v := range tt.want {
				if gotV, ok := fields[k]; !ok || gotV != v {
					t.Errorf("fields[%q] = %v, want %v", k, gotV, v)
				}
			}
		})
	}
}

func TestCatalog(t *testing.T) {
	info, ok := Catalog[NameSetConfidential]
	if !ok {
		t.Fatal("setConfidential missing from Catalog")
	}
	if !slices.Contains(info.Scopes, "confidential:read") || info.Commutative {
		t.Errorf("setConfidential = %+v", info)
	}
	if Catalog[NameAddLabel].Risk != "low" || Catalog[NameSetConfidential].Risk != "high" {
		t.Error("risk levels do not match the specs")
	}
	if Catalog[NameUpdateItemFields].Reasons["item.not_found"] != 404 {
		t.Errorf("updateItemFields reasons = %v", Catalog[NameUpdateItemFields].Reasons)
	}
	if !Catalog[NameAddLabel].Commutative {
		t.Error("addLabel should be commutative")
	}
	// Scopes may be empty: such mutations are for humans signed in with a
	// session only, never for tokens.
	for name, info := range Catalog {
		if info.Version < 1 || len(info.Events) == 0 || (info.Risk != "low" && info.Risk != "high") {
			t.Errorf("%s: incomplete %+v", name, info)
		}
	}
}
