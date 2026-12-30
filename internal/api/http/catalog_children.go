package http

import (
	"net/http"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/httputil"
)

type catalogChildCursorPayload struct {
	MediaServerID string `json:"media_server_id"`
	ParentID      string `json:"parent_id"`
	Number        int64  `json:"number"`
	ItemID        string `json:"item_id"`
}

func (s *Server) handleCatalogChildren(w http.ResponseWriter, r *http.Request) {
	limit, fields := catalogLimit(r)
	query := core.CatalogChildQuery{
		MediaServerID: r.PathValue("id"), ParentID: r.PathValue("item_id"), Limit: limit + 1,
	}
	after, cursorFields := catalogChildCursor(r, query)
	fields = append(fields, cursorFields...)
	if len(fields) > 0 {
		s.writeValidation(w, r, fields)
		return
	}
	query.After = after
	items, err := s.catalog.Children(r.Context(), query)
	if err != nil {
		writeError(w, r, s.logger, err)
		return
	}
	items, next := catalogChildPage(items, limit, query)
	writeJSON(w, r, s.logger, http.StatusOK, catalogItemsResponse{
		Items: catalogItemDTOs(items), Limit: limit, NextCursor: next,
	})
}

func catalogChildCursor(
	r *http.Request, query core.CatalogChildQuery,
) (*core.CatalogChildPosition, []httputil.FieldError) {
	var payload catalogChildCursorPayload
	present, fields := decodeCatalogCursorQuery(r, &payload)
	if !present || len(fields) > 0 {
		return nil, fields
	}
	position := &core.CatalogChildPosition{Number: payload.Number, ItemID: payload.ItemID}
	probe := core.CatalogChildQuery{
		MediaServerID: catalogCursorProbeID, ParentID: "item", ParentType: core.CatalogTypeSeries,
		Limit: 1, After: position,
	}
	if !probe.Valid() || payload.MediaServerID != query.MediaServerID || payload.ParentID != query.ParentID {
		return nil, []httputil.FieldError{catalogField("cursor", "does not match this query")}
	}
	return position, nil
}

func catalogChildPage(
	items []core.CatalogItemStats, limit int, query core.CatalogChildQuery,
) ([]core.CatalogItemStats, string) {
	if len(items) <= limit {
		return items, ""
	}
	items = items[:limit]
	last := items[len(items)-1].Item.ChildPosition()
	return items, encodeCatalogCursor(catalogChildCursorPayload{
		MediaServerID: query.MediaServerID, ParentID: query.ParentID, Number: last.Number, ItemID: last.ItemID,
	})
}
