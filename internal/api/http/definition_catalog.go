package http

import (
	"context"
	"net/http"
	"strings"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/httputil"
	"github.com/BonzTM/bloom/internal/indexer/definition"
	"github.com/BonzTM/bloom/internal/indexer/sets"
)

// definitionCatalog tells which sites an operator can add. *sets.Catalog satisfies it.
type definitionCatalog interface {
	Sites(ctx context.Context) ([]sets.AvailableSite, error)
	Form(ctx context.Context, siteID string) (sets.SiteForm, error)
}

type availableSitesResponse struct {
	Items []availableSiteResponse `json:"items"`
}

type availableSiteResponse struct {
	ID          string                  `json:"id"`
	Name        string                  `json:"name"`
	Type        string                  `json:"type,omitempty"`
	Language    string                  `json:"language,omitempty"`
	Description string                  `json:"description,omitempty"`
	MediaKinds  []core.IndexerMediaKind `json:"media_kinds"`
	// MayNeedHelper is a hint of the definition. Only an answer of the site shows a bot check.
	MayNeedHelper bool   `json:"may_need_helper,omitempty"`
	Problem       string `json:"problem,omitempty"`
}

type siteFormResponse struct {
	availableSiteResponse

	DefinitionChecksum string                `json:"definition_checksum"`
	Addresses          []string              `json:"addresses"`
	TakesHelper        bool                  `json:"takes_helper,omitempty"`
	Settings           []siteSettingResponse `json:"settings"`
}

type siteSettingResponse struct {
	Name    string              `json:"name"`
	Type    string              `json:"type"`
	Label   string              `json:"label"`
	Secret  bool                `json:"secret"`
	Default string              `json:"default,omitempty"`
	Options []siteSettingOption `json:"options,omitempty"`
	Note    []siteNotePart      `json:"note,omitempty"`
}

// siteNotePart is a text, or a link with the host to which it leads.
type siteNotePart struct {
	Text string `json:"text"`
	URL  string `json:"url,omitempty"`
	Host string `json:"host,omitempty"`
}

type siteSettingOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

func availableSiteDTO(site sets.AvailableSite) availableSiteResponse {
	kinds := site.MediaKinds
	if kinds == nil {
		kinds = []core.IndexerMediaKind{}
	}
	return availableSiteResponse{
		ID: site.ID, Name: site.Name, Type: site.Type, Language: site.Language, Description: site.Description,
		MediaKinds: kinds, MayNeedHelper: site.MayNeedHelper, Problem: site.Problem,
	}
}

func siteFormDTO(form sets.SiteForm) siteFormResponse {
	response := siteFormResponse{
		availableSiteResponse: availableSiteDTO(form.AvailableSite), DefinitionChecksum: form.Checksum, Addresses: append([]string{}, form.Addresses...), TakesHelper: form.TakesHelper,
		Settings: make([]siteSettingResponse, 0, len(form.Settings)),
	}
	for _, setting := range form.Settings {
		response.Settings = append(response.Settings, siteSettingDTO(setting))
	}
	return response
}

func siteSettingDTO(setting definition.Setting) siteSettingResponse {
	response := siteSettingResponse{
		Name: setting.Name, Type: setting.Type, Label: setting.Label, Secret: setting.Secret(), Default: setting.Default,
	}
	if strings.HasPrefix(setting.Type, "info") {
		response.Default = "" // Its text can have HTML in it. Note has the clean form.
	}
	for _, part := range setting.Note() {
		response.Note = append(response.Note, siteNotePart(part))
	}
	for _, option := range setting.Options {
		response.Options = append(response.Options, siteSettingOption(option))
	}
	return response
}

func (s *Server) handleListAvailableSites(w http.ResponseWriter, r *http.Request) {
	sites, err := s.definitionCatalog.Sites(r.Context())
	if err != nil {
		writeError(w, r, s.logger, err)
		return
	}
	response := availableSitesResponse{Items: make([]availableSiteResponse, 0, len(sites))}
	for _, site := range sites {
		response.Items = append(response.Items, availableSiteDTO(site))
	}
	writeJSON(w, r, s.logger, http.StatusOK, response)
}

// handleGetStoredSiteForm is for a change of a site, which keeps its own definition.
func (s *Server) handleGetStoredSiteForm(w http.ResponseWriter, r *http.Request) {
	id, ok := s.pathID(w, r)
	if !ok {
		return
	}
	version := r.URL.Query().Get("version")
	if version != "" && version != "newer" {
		s.writeValidation(w, r, []httputil.FieldError{{Field: "version", Code: "invalid", Message: "must be newer, or absent"}})
		return
	}
	form, err := s.indexerSites.Form(r.Context(), id, version == "newer")
	if err != nil {
		writeError(w, r, s.logger, err)
		return
	}
	writeJSON(w, r, s.logger, http.StatusOK, siteFormDTO(form))
}

func (s *Server) handleGetSiteForm(w http.ResponseWriter, r *http.Request) {
	form, err := s.definitionCatalog.Form(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, r, s.logger, err)
		return
	}
	writeJSON(w, r, s.logger, http.StatusOK, siteFormDTO(form))
}
