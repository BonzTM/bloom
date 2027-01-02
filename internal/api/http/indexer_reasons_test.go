package http

import (
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

// constantsOf reads the texts of all constants of a type from the source, so that a new one
// cannot be forgotten here.
func constantsOf(t *testing.T, folder, kind string) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(folder, "*.go"))
	if err != nil {
		t.Fatal(err)
	}
	var found []string
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(node ast.Node) bool {
			value, ok := node.(*ast.ValueSpec)
			if !ok {
				return true
			}
			if named, ok := value.Type.(*ast.Ident); !ok || named.Name != kind {
				return true
			}
			for _, one := range value.Values {
				if literal, ok := one.(*ast.BasicLit); ok && literal.Kind == token.STRING {
					text, err := strconv.Unquote(literal.Value)
					if err != nil {
						t.Fatal(err)
					}
					found = append(found, text)
				}
			}
			return true
		})
	}
	return found
}

// Each reason that a check of a site can end with is in the contract, and so is each that a
// site waits for.
func TestEveryIndexerReasonIsInTheContract(t *testing.T) {
	h, cookie := newIndexerHarness(t)
	document := loadOpenAPI(t)
	// These never reach an answer: blocked has the reason of the refusal, Bloom signs in by itself
	// for signed_out, and stopped and canceled end with the module or the request.
	hidden := []string{string(core.IndexerBlocked), string(core.IndexerSignedOut), "stopped", "canceled", "body_too_large", "answer_too_large", "unreachable"}
	kinds := constantsOf(t, "../../core", "IndexerErrorKind")
	refusals := append(constantsOf(t, "../../outbound", "Reason"), "login_elsewhere", "bot_check_elsewhere")
	if len(kinds) < 25 || len(refusals) < 15 {
		t.Fatalf("found %d kinds and %d refusals, so this shows nothing", len(kinds), len(refusals))
	}
	check := func(reason string, err error) {
		t.Helper()
		if slices.Contains(hidden, reason) {
			return
		}
		for code, answer := range map[string]error{
			"indexer_check_failed": err,
			"indexer_site_waits":   &core.IndexerPauseError{Pause: core.IndexerPauseWait, Until: time.Now().Add(time.Hour), Reason: reason},
		} {
			h.indexerSites.err = answer
			response := h.sendJSON(t, http.MethodPost, indexerSitesPath, indexerSiteBody, cookie)
			if body := response.Body.String(); !strings.Contains(body, `"code":"`+code+`"`) || !strings.Contains(body, `"reason":"`+reason+`"`) {
				t.Errorf("%s: %d %s", reason, response.Code, body)
			}
			value, decodeErr := decodeContractJSON(response.Body.Bytes())
			if decodeErr == nil {
				decodeErr = validateOpenAPIValue(document, "#/components/schemas/ErrorResponse", value)
			}
			if decodeErr != nil {
				t.Errorf("%s with %s does not match the contract: %.200v", code, reason, decodeErr)
			}
		}
	}
	for _, kind := range kinds {
		check(kind, &core.IndexerError{Operation: "search", Kind: core.IndexerErrorKind(kind)})
	}
	for _, reason := range refusals {
		kind := core.IndexerBlocked
		if reason == "certificate" {
			kind = core.IndexerUnavailable
		}
		if reason != "timeout" {
			check(reason, &core.IndexerError{Operation: "search", Kind: kind, Reason: reason})
		}
	}
}
