package mediaserver

import (
	"context"
	"fmt"
	"strconv"

	"github.com/BonzTM/bloom/internal/core"
)

// WatchLinks returns where a viewer can open a title the library holds, one
// link per media server. Servers without a public address are skipped for
// everyone but operators.
func (s *Service) WatchLinks(
	ctx context.Context, kind core.MediaKind, providerID string, operator bool,
) ([]core.WatchLink, error) {
	if s.catalogTitles == nil {
		return []core.WatchLink{}, nil
	}
	tmdbID, err := strconv.ParseInt(providerID, 10, 64)
	if err != nil {
		return nil, core.ErrInvalidArgument
	}
	callCtx, cancel := dependencyContext(ctx)
	defer cancel()
	copies, err := s.catalogTitles.ListTitleCopies(callCtx, kind, tmdbID, core.MaxTitleCopies)
	if err != nil {
		return nil, fmt.Errorf("list title copies: %w", err)
	}
	return core.WatchLinks(copies, operator), nil
}
