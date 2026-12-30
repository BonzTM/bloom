package sonarr

import (
	"encoding/json"
	"testing"

	sonarrapi "github.com/BonzTM/bloom/internal/downloadmanager/sonarr/api"
)

// The generator writes an explicit null for every unset nullable field unless
// oapi-codegen.yaml overrides the json tag.
func TestRequestOmitsUnsetFields(t *testing.T) {
	body, err := json.Marshal(sonarrapi.SeriesResource{})
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != "{}" {
		t.Fatalf("empty request = %s, want {}", body)
	}
}
