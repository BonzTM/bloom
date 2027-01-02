package sets

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/indexer/definition"
	"github.com/BonzTM/bloom/internal/indexer/own"
)

// catalogPage is how many files are in memory at a time. A file has up to 256 KB.
const catalogPage = 50

// catalogTries bounds how often a set is read for one answer.
const catalogTries = 3

// AvailableSite is a site that an operator can look for in the list.
type AvailableSite struct {
	ID, Name string
	// Type is public, semi-private, private, or empty when Bloom does not know it.
	Type, Language, Description string
	MediaKinds                  []core.IndexerMediaKind
	// MayNeedHelper says that the definition mentions the helper for bot checks.
	MayNeedHelper bool
	// Problem is why Bloom cannot use the site, in words for an operator. It is empty for
	// a site that can be added.
	Problem string
}

// SiteForm is what an operator enters for a site.
type SiteForm struct {
	AvailableSite

	// Checksum is the one of the definition.
	Checksum string

	// Addresses are the ones of the definition. The first one is the usual one.
	Addresses []string
	// TakesHelper says that the helper can pass a bot check for it. Bloom reaches some sites with
	// code of its own, which knows none.
	TakesHelper bool
	Settings    []definition.Setting
}

// CatalogStore is what the catalog needs from the storage.
type CatalogStore interface {
	DefinitionSource(ctx context.Context) (core.DefinitionSourceState, error)
	DefinitionState(ctx context.Context, problems int) (core.DefinitionSourceState, *core.DefinitionSetSummary, error)
	core.DefinitionReader
}

// Catalog tells which sites the set in use has. It keeps the short result of reading all
// files for one set.
type Catalog struct {
	store  CatalogStore
	logger *slog.Logger
	// reading lets one request at a time read all files.
	reading chan struct{}
	// setID and sites belong to whoever is reading. They are of the last set that was read.
	setID string
	sites []AvailableSite
}

// NewCatalog validates the store.
func NewCatalog(store CatalogStore, logger *slog.Logger) (*Catalog, error) {
	if store == nil || logger == nil {
		return nil, errors.New("definition catalog: all dependencies are required")
	}
	return &Catalog{store: store, logger: logger, reading: make(chan struct{}, 1)}, nil
}

// Sites returns all sites in the order of their names. Before the first set, these are only
// the ones that no definition describes.
func (c *Catalog) Sites(ctx context.Context) ([]AvailableSite, error) {
	select {
	case c.reading <- struct{}{}:
		defer func() { <-c.reading }()
	case <-ctx.Done():
		return nil, context.Cause(ctx)
	}
	source, err := c.store.DefinitionSource(ctx)
	// Two new sets in the meantime remove the one that is read, maybe halfway. Then the
	// current one is read.
	for range catalogTries {
		if err != nil {
			return nil, err
		}
		if c.sites != nil && c.setID == source.SetID {
			return slices.Clone(c.sites), nil
		}
		sites, readErr := c.read(ctx, source.SetID)
		if readErr != nil {
			return nil, readErr
		}
		c.setID, c.sites = source.SetID, sites
		source, err = c.store.DefinitionSource(ctx)
	}
	if err == nil && c.setID != source.SetID {
		err = fmt.Errorf("the set of definitions changes all the time: %w", core.ErrDatabaseBusy)
	}
	if err != nil {
		return nil, err
	}
	return slices.Clone(c.sites), nil
}

func (c *Catalog) read(ctx context.Context, setID string) ([]AvailableSite, error) {
	sites, inSet := []AvailableSite{}, map[string]bool{}
	for last := ""; setID != ""; {
		page, err := c.store.Definitions(ctx, setID, last, catalogPage)
		if err != nil {
			return nil, err
		}
		for _, file := range page {
			if ctx.Err() != nil {
				return nil, context.Cause(ctx)
			}
			last = file.SiteID
			if _, known := own.File(file.SiteID); known {
				continue // Bloom reaches it without this file.
			}
			site, _, problem := available(fromSet(file))
			definition.LogFault(c.logger, file.SiteID, problem)
			sites = append(sites, site)
			inSet[file.SiteID] = true
		}
		if len(page) < catalogPage {
			break
		}
	}
	sites = append(sites, ownCodeSites(inSet)...)
	slices.SortFunc(sites, func(a, b AvailableSite) int {
		return cmp.Or(cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), cmp.Compare(a.ID, b.ID))
	})
	return sites, nil
}

// fromSet refuses a file that looks like a site with code of its own. Only Bloom makes those.
func fromSet(file core.SiteDefinition) core.SiteDefinition {
	if own.IsSite(file.Content) {
		file.Problem = cmp.Or(file.Problem, "it is no definition")
	}
	return file
}

// available reads one file. The definition is nil when that is not possible.
func available(file core.SiteDefinition) (AvailableSite, *definition.Definition, *definition.Error) {
	site := AvailableSite{ID: file.SiteID, Name: cmp.Or(file.Name, file.SiteID), Type: file.Type}
	if file.Problem != "" {
		site.Problem = unreadable(file.Problem)
		return site, nil, nil
	}
	if about, known := own.Describe(file.Content); known {
		return describe(site, about), about, nil
	}
	// The file was readable for the version of Bloom that stored it.
	read, err := definition.Read(file.Content)
	if err != nil {
		problem, _ := errors.AsType[*definition.Error](err)
		site.Problem = unreadable(err.Error())
		return site, nil, problem
	}
	site = describe(site, read)
	site.MayNeedHelper = slices.ContainsFunc(read.Settings, func(setting definition.Setting) bool { return setting.Type == "info_flaresolverr" })
	site.Problem = read.Missing()
	return site, read, nil
}

// describe fills in what the definition says. The copy of a site comes without the name and
// the type that the set has beside each file.
func describe(site AvailableSite, read *definition.Definition) AvailableSite {
	site.Name, site.Type = cmp.Or(read.Name, site.Name), read.Type
	site.Language, site.Description, site.MediaKinds = read.Language, read.Description, read.Offers().MediaKinds()
	return site
}

func unreadable(reason string) string { return "Bloom cannot read its definition: " + reason }

// Set returns the set in use, without its files. It returns ErrNotFound before the first one.
func (c *Catalog) Set(ctx context.Context) (core.DefinitionSet, error) {
	_, set, err := c.store.DefinitionState(ctx, 1)
	if err != nil {
		return core.DefinitionSet{}, err
	}
	if set == nil {
		return core.DefinitionSet{}, core.ErrNotFound
	}
	return set.Set, nil
}

// File returns the definition of a site, and the set that it is from. It returns ErrNotFound
// for a site that the set in use does not describe.
func (c *Catalog) File(ctx context.Context, siteID string) (core.SiteDefinition, core.DefinitionSet, error) {
	set, err := c.Set(ctx)
	if err != nil {
		return core.SiteDefinition{}, core.DefinitionSet{}, err
	}
	file, err := c.store.Definition(ctx, set.ID, siteID)
	return file, set, err
}

// Form returns what an operator enters for a site of the set in use. It returns
// ErrNotFound for every site that the set does not describe.
func (c *Catalog) Form(ctx context.Context, siteID string) (SiteForm, error) {
	if file, known := own.File(siteID); known {
		return FormOf(file), nil
	}
	source, err := c.store.DefinitionSource(ctx)
	if err != nil {
		return SiteForm{}, err
	}
	file, err := c.store.Definition(ctx, source.SetID, siteID)
	if err != nil {
		return SiteForm{}, fmt.Errorf("site %q: %w", siteID, err)
	}
	return FormOf(fromSet(file)), nil
}

// FormOf reads one file. It is also for the copy of a definition that a site keeps.
func FormOf(file core.SiteDefinition) SiteForm {
	site, read, _ := available(file) //nolint:errcheck // The list has logged it.
	form := SiteForm{AvailableSite: site, Checksum: file.Checksum(), TakesHelper: !own.IsSite(file.Content)}
	if read != nil {
		form.Addresses, form.Settings = read.Links, read.Settings
	}
	return form
}
