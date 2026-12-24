package app

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"ferry/internal/spec"
)

func TestSettingsAdFilteringJSONAndOmissionRoundTrip(t *testing.T) {
	session, _ := emptySession()
	_, _, settings := session.Services()
	value, err := settings.Get(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := &spec.AdFilteringConfig{Mode: "optimal", Categories: []string{}, AllowDomains: []string{"safe.example"}, CustomBlockDomains: []string{"ad.example"}}
	value.AdFiltering = want
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	var decoded SettingsValue
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(decoded.AdFiltering, want) {
		t.Fatalf("decode lost config: %+v", decoded.AdFiltering)
	}
	if err := settings.Set(context.Background(), decoded); err != nil {
		t.Fatal(err)
	}
	var legacy map[string]json.RawMessage
	if err := json.Unmarshal(data, &legacy); err != nil {
		t.Fatal(err)
	}
	delete(legacy, "adFiltering")
	data, err = json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatal(err)
	}
	if err := settings.Set(context.Background(), decoded); err != nil {
		t.Fatal(err)
	}
	actual, err := settings.Get(context.Background())
	if err != nil || !reflect.DeepEqual(actual.AdFiltering, want) {
		t.Fatalf("omission lost config: %+v, %v", actual.AdFiltering, err)
	}
}

func TestSettingsValueCloneCopiesAdFilteringSlices(t *testing.T) {
	original := SettingsValue{AdFiltering: &spec.AdFilteringConfig{Categories: []string{"ads"}, AllowDomains: []string{"safe.example"}, CustomBlockDomains: []string{"block.example"}, CustomLists: []spec.AdFilterList{{ID: "list", Name: "List", URL: "https://example.com/list.txt", Enabled: true}}}}
	cloned := original.clone()
	cloned.AdFiltering.Categories[0] = "privacy"
	cloned.AdFiltering.AllowDomains[0] = "changed.example"
	cloned.AdFiltering.CustomBlockDomains[0] = "changed.example"
	cloned.AdFiltering.CustomLists[0].ID = "changed"
	if original.AdFiltering.Categories[0] != "ads" || original.AdFiltering.AllowDomains[0] != "safe.example" || original.AdFiltering.CustomBlockDomains[0] != "block.example" || original.AdFiltering.CustomLists[0].ID != "list" {
		t.Fatalf("clone shared AdFiltering storage: %+v", original.AdFiltering)
	}
}
