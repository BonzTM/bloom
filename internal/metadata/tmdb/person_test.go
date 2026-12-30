package tmdb

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/BonzTM/bloom/internal/core"
)

const personFixture = `{"id":31,"name":"Tom Example","biography":"First.\r\n\r\nSecond.\u0000","known_for_department":"Acting",
"birthday":"1956-07-09","deathday":null,"place_of_birth":"Concord, California","profile_path":"/tom.jpg","imdb_id":"nm0000158",
"combined_credits":{"cast":[
{"id":1,"media_type":"movie","title":"Old Hit","release_date":"1994-06-23","character":"Lead","popularity":5,"vote_count":900,"poster_path":"/old.jpg","overview":"Plot"},
{"id":2,"media_type":"tv","name":"New Show","first_air_date":"2024-01-01","character":"Guest","popularity":50,"vote_count":10},
{"id":1,"media_type":"movie","title":"Old Hit","release_date":"1994-06-23","character":"Twin","popularity":5,"vote_count":900},
{"id":3,"media_type":"tv","name":"Late Show","first_air_date":"2025-01-01","character":"Self","genre_ids":[10767]},
{"id":4,"media_type":"movie","title":"Documentary","release_date":"","character":"Self - Guest","vote_count":5000},
{"id":"bad","media_type":"movie"},{"id":5,"title":"No kind"}],
"crew":[{"id":1,"media_type":"movie","title":"Old Hit","release_date":"1994-06-23","job":"Producer"},
{"id":6,"media_type":"movie","title":"Directed","release_date":"2010-01-01","job":"Director","popularity":-1}]}}`

func TestClientPersonGathersEachTitleOnce(t *testing.T) {
	metrics := &metadataMetricsRecorder{}
	client := newDetailClient(t, "/3/person/31", personAppend, personFixture, metrics)
	person, err := client.Person(t.Context(), 31)
	if err != nil {
		t.Fatalf("Person: %v", err)
	}
	if person.Name != "Tom Example" || person.Biography != "First.\n\nSecond." || person.IMDbID != "nm0000158" ||
		person.Birthday == nil || person.Deathday != nil || person.Birthplace != "Concord, California" {
		t.Fatalf("person = %+v", person)
	}
	got := make([]string, 0, len(person.Credits))
	for _, credit := range person.Credits {
		got = append(got, fmt.Sprint(credit.Title, credit.Characters, credit.Jobs))
	}
	want := []string{"New Show[Guest] []", "Directed[] [Director]", "Old Hit[Lead Twin] [Producer]", "Documentary[Self - Guest] []"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("credits = %v, want %v", got, want)
	}
	if len(person.KnownFor) != 2 || person.KnownFor[0].Title != "Old Hit" || person.KnownFor[0].Overview != "" {
		t.Fatalf("known for = %+v", person.KnownFor)
	}
	if metrics.skipped["person"] != 2 {
		t.Fatalf("skipped = %v, want 2", metrics.skipped)
	}
}

func TestDecodePersonBoundsTheFilmographyByPopularity(t *testing.T) {
	credits := make([]string, 0, core.MaxMetadataPersonCredits+1)
	for id := range core.MaxMetadataPersonCredits + 1 {
		credits = append(credits, fmt.Sprintf(`{"id":%d,"media_type":"movie","title":"T","job":"Writer","popularity":%d}`, id+1, id))
	}
	body := `{"id":7,"name":"Writer","known_for_department":"Writing","combined_credits":{"crew":[` + strings.Join(credits, ",") + `]}}`
	person, _, err := decodePerson([]byte(body), 7)
	if err != nil || len(person.Credits) != core.MaxMetadataPersonCredits || len(person.KnownFor) != core.MaxMetadataKnownFor {
		t.Fatalf("credits = %d, known for = %d, %v", len(person.Credits), len(person.KnownFor), err)
	}
	for _, credit := range person.Credits {
		if credit.ProviderID == "1" {
			t.Fatal("the least popular title was kept over a more popular one")
		}
	}
}

func TestBiographyCutsAtACharacterBoundary(t *testing.T) {
	cut := biography(strings.Repeat("é", core.MaxMetadataBiographyBytes))
	if len(cut) != core.MaxMetadataBiographyBytes || strings.Trim(cut, "é") != "" {
		t.Fatalf("biography length = %d", len(cut))
	}
	if odd := biography("x" + strings.Repeat("é", core.MaxMetadataBiographyBytes)); len(odd) != core.MaxMetadataBiographyBytes-1 {
		t.Fatalf("odd biography length = %d", len(odd))
	}
}

func TestClientPersonRejectsAnUnusableAnswer(t *testing.T) {
	for _, body := range []string{`{"id":32,"name":"Other"}`, `{"id":31,"name":" "}`, `[]`} {
		client := newFixtureClient(t, "/3/person/31", body, nil)
		if _, err := client.Person(t.Context(), 31); !errors.Is(err, core.ErrMetadataMalformed) {
			t.Errorf("Person(%s) error = %v", body, err)
		}
	}
	client := newFixtureClient(t, "/3/person/31", `{}`, nil)
	if _, err := client.Person(t.Context(), 0); !errors.Is(err, core.ErrInvalidArgument) {
		t.Fatalf("Person(0) error = %v", err)
	}
}
