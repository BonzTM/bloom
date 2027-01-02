package indexer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/indexer/bydefinition"
	"github.com/BonzTM/bloom/internal/indexer/definition"
	"github.com/BonzTM/bloom/internal/indexer/own"
	"github.com/BonzTM/bloom/internal/indexer/sets"
	"github.com/BonzTM/bloom/internal/outbound"
	"github.com/BonzTM/bloom/internal/secrets"
)

// settingsPurpose is not the one of an API key. An older version would take the settings for
// one, and send them to the site. With another purpose it cannot open them.
const settingsPurpose = "indexer-site-settings"

// maxSettingBytes bounds one setting, so that each of them can be a credential.
const maxSettingBytes = outbound.MaxSecretBytes

// Definitions has the files of the set in use. *sets.Catalog satisfies it.
type Definitions interface {
	// Set returns the set in use, or ErrNotFound.
	Set(ctx context.Context) (core.DefinitionSet, error)
	// File returns the definition of a site and its set, or ErrNotFound.
	File(ctx context.Context, siteID string) (core.SiteDefinition, core.DefinitionSet, error)
}

// DefinitionSiteFactory returns the client for a site with a definition. values are all
// settings, also the secret ones.
type DefinitionSiteFactory func(site core.IndexerSite, content []byte, values map[string]string, admit func(context.Context) error, passes bydefinition.Passes) (SiteClient, error)

// NewDefinitionSites returns the factory outside of tests. All sites share the reader, which
// limits their work together.
func NewDefinitionSites(reader *definition.Reader, clock core.Clock, logger *slog.Logger) DefinitionSiteFactory {
	return func(site core.IndexerSite, content []byte, values map[string]string, admit func(context.Context) error, passes bydefinition.Passes) (SiteClient, error) {
		read, err := readCopy(content)
		if problem, ok := errors.AsType[*definition.Error](err); ok {
			definition.LogFault(logger, site.Definition.ID, problem)
		}
		if err != nil {
			return nil, err
		}
		if own.IsSite(content) {
			return own.New(own.Config{
				Content: content, Address: site.Address, Settings: values, SecretNames: site.Definition.SecretNames,
				CallGap: site.CallGap(), Hosts: site.Hosts, Admit: admit, Reader: reader, Clock: clock,
			})
		}
		return bydefinition.New(bydefinition.Config{
			Site:    definition.Site{Definition: read, Address: site.Address, Settings: values, SecretNames: site.Definition.SecretNames},
			CallGap: site.CallGap(), Hosts: site.Hosts, Admit: admit, Reader: reader, Clock: clock, Passes: passes,
		})
	}
}

// The service finds out with a type assertion what a client can do. So the compiler has to check
// that both can sign in and keep a session: otherwise a changed method would only switch that off.
var (
	_ signer        = (*bydefinition.Client)(nil)
	_ sessionKeeper = (*bydefinition.Client)(nil)
	_ loginLooker   = (*bydefinition.Client)(nil)
	_ signer        = (*own.Client)(nil)
	_ sessionKeeper = (*own.Client)(nil)
)

var errUnknownOwnSite = errors.New("this version of Bloom does not know the site")

// readCopy reads the definition that a site keeps. A later version of Bloom can have lost
// the way to read its format. Then this site fails, and only this one.
func readCopy(content []byte) (*definition.Definition, error) {
	if own.IsSite(content) {
		if about, known := own.Describe(content); known {
			return about, nil
		}
		return nil, &core.IndexerError{Operation: "read", Kind: core.IndexerNeedsNewer, Err: errUnknownOwnSite}
	}
	read, err := definition.Read(content)
	if err == nil && read.Missing() != "" { // A later version could do it, before a step back.
		return nil, &core.IndexerError{Operation: "read", Kind: core.IndexerNeedsNewer, Err: errors.New(read.Missing())}
	}
	if err != nil {
		return nil, &core.IndexerError{Operation: "read", Kind: core.IndexerUnreadable, Err: err}
	}
	return read, nil
}

func isNeedsNewer(err error) bool {
	failed, ok := errors.AsType[*core.IndexerError](err)
	return ok && failed.Kind == core.IndexerNeedsNewer
}

// shown is what an operator sees of stored sites. One that needs a later version of Bloom has
// no failure, also when a version before this one noted one. What a definition before asked for
// is not shown.
func (s *Service) shown(ctx context.Context, sites ...core.IndexerSite) ([]core.IndexerSite, error) {
	for index, site := range sites {
		if site.Definition == nil {
			continue
		}
		stored, err := s.Store.GetIndexerSite(ctx, site.ID)
		if errors.Is(err, core.ErrNotFound) {
			continue // Somebody has removed it since.
		}
		if err != nil {
			return nil, err
		}
		read, err := readCopy(stored.DefinitionContent)
		switch {
		case isNeedsNewer(err):
			used := *site.Definition
			used.NeedsNewer = true
			sites[index].Definition, sites[index].Failure = &used, nil
		case err == nil:
			sites[index].Definition = withoutGoneSettings(stored, read).Definition
		}
		if own.IsSite(stored.DefinitionContent) {
			sites[index].Definition.Update = core.DefinitionUpdate{} // An older version can have looked for one.
		}
	}
	return sites, nil
}

// credentials are what Bloom needs to reach a site, besides its address.
type credentials struct {
	key core.SecretText
	// secrets are the secret settings of a site with a definition, and content is its copy
	// of the definition.
	secrets map[string]core.SecretText
	content []byte
	// once are the codes of an app that somebody entered now. They are never stored. What is
	// stored is an empty secret with that name, so that Bloom knows that the login needs one.
	once map[string]core.SecretText
}

// sealed is the text to encrypt. It is empty for a site with an API and without a key. One
// with a definition always has it: an older version calls a site without one.
func (c credentials) sealed() ([]byte, error) {
	if c.content == nil {
		return []byte(c.key.Reveal()), nil
	}
	return json.Marshal(c.revealed())
}

// names are the stored secrets. The mark of a code that was used is none.
func (c credentials) names() []string {
	return slices.DeleteFunc(slices.Sorted(maps.Keys(c.secrets)), func(name string) bool { return c.secrets[name] == (core.SecretText{}) })
}

func (c credentials) revealed() map[string]string {
	values := make(map[string]string, len(c.secrets))
	for name, secret := range c.secrets {
		values[name] = secret.Reveal()
	}
	return values
}

func (s *Service) storedCredentials(stored core.IndexerSiteRecord) (credentials, error) {
	found := credentials{content: stored.DefinitionContent}
	if stored.Definition == nil && !stored.HasAPIKey || stored.Definition != nil && len(stored.Definition.SecretNames) == 0 {
		return found, nil
	}
	text, err := s.Cipher.Decrypt(stored.CredentialCiphertext, credentialContext(stored.IndexerSite))
	if err != nil {
		// Bloom has another BLOOM_SECRET_KEY now, or an older version wrote over the settings of
		// a site with a definition.
		return credentials{}, &core.IndexerError{Operation: "read", Kind: core.IndexerMissingCredentials, Err: err}
	}
	defer clear(text)
	if stored.Definition == nil {
		found.key = core.NewSecretText(string(text))
		return found, nil
	}
	var values map[string]string
	if err := json.Unmarshal(text, &values); err != nil {
		return credentials{}, fmt.Errorf("read the settings of indexer site %s: %w", stored.ID, errors.New("not valid JSON"))
	}
	found.secrets = make(map[string]core.SecretText, len(values))
	for name, value := range values {
		found.secrets[name] = core.NewSecretText(value)
	}
	return found, nil
}

func settingsContext(site core.IndexerSite, origin string) secrets.Context {
	return secrets.Context{Purpose: settingsPurpose, RecordID: site.ID, Kind: site.Definition.ID, BaseURL: origin}
}

// errNoHelper is for a site that Bloom reaches with code of its own, which knows no bot check.
func errNoHelper() error {
	return &core.IndexerSiteFieldError{Field: "use_helper", Code: "not_supported"}
}

func refusedDefinition(code string) error {
	return &core.IndexerSiteFieldError{Field: "definition_id", Code: code}
}

// defined gives a new site its definition of the set in use, and what the operator entered.
// The set can change behind an open form. So the operator has to have seen this definition:
// a password of their form can be an ordinary text in another one.
func (s *Service) defined(ctx context.Context, site core.IndexerSite, settings Settings) (core.IndexerSite, credentials, error) {
	if settings.DefinitionChecksum == "" {
		return site, credentials{}, &core.IndexerSiteFieldError{Field: "definition_checksum", Code: "required"}
	}
	file, set, err := s.newFile(ctx, settings.DefinitionID)
	if errors.Is(err, core.ErrNotFound) {
		return site, credentials{}, refusedDefinition("invalid")
	}
	if err != nil {
		return site, credentials{}, err
	}
	if settings.DefinitionChecksum != file.Checksum() {
		return site, credentials{}, core.ErrIndexerDefinitionChanged
	}
	read, err := readCopy(file.Content)
	if err != nil || file.Problem != "" {
		return site, credentials{}, refusedDefinition("not_supported")
	}
	if settings.wantsHelper() && own.IsSite(file.Content) {
		return site, credentials{}, errNoHelper()
	}
	site.Definition = &core.IndexerSiteDefinition{ID: file.SiteID, Format: file.Format, Version: set.Version, Source: set.Address, Delay: read.RequestDelay, UsesHelper: settings.wantsHelper()}
	return enter(site, credentials{content: file.Content}, read, settings.Values)
}

// newFile is what a new site keeps, and where it comes from. A site that Bloom itself can reach
// never comes from a set. A stored site stays what it is, also when a later version of Bloom
// can reach it.
func (s *Service) newFile(ctx context.Context, id string) (core.SiteDefinition, core.DefinitionSet, error) {
	if file, known := own.File(id); known {
		return file, core.DefinitionSet{Version: own.Version}, nil
	}
	return s.fileOfSet(ctx, id)
}

// fileOfSet refuses a file that would make a site with the own code.
func (s *Service) fileOfSet(ctx context.Context, id string) (core.SiteDefinition, core.DefinitionSet, error) {
	file, set, err := s.Definitions.File(ctx, id)
	if own.IsSite(file.Content) {
		file.Problem = "it is no definition"
	}
	return file, set, err
}

// newerFile is the only way from a stored site to the set in use. One that Bloom itself can
// reach has no file there, whatever the set has under its name.
func (s *Service) newerFile(ctx context.Context, stored core.IndexerSiteRecord) (core.SiteDefinition, core.DefinitionSet, error) {
	file, set, err := s.fileOfSet(ctx, stored.Definition.ID)
	if err == nil && own.IsSite(stored.DefinitionContent) {
		return core.SiteDefinition{}, set, core.ErrNotFound
	}
	return file, set, err
}

// redefined returns the changed site with what it uses from now on, and whether a call to it
// depends on the change.
func (s *Service) redefined(ctx context.Context, stored core.IndexerSiteRecord, next core.IndexerSite, settings Settings) (core.IndexerSite, credentials, bool, error) {
	if settings.DefinitionID != "" && settings.DefinitionID != stored.Definition.ID {
		return next, credentials{}, false, &core.IndexerSiteFieldError{Field: "definition_id", Code: "invalid"}
	}
	if len(settings.Values) > 0 && settings.DefinitionChecksum == "" {
		return next, credentials{}, false, &core.IndexerSiteFieldError{Field: "definition_checksum", Code: "required"}
	}
	if settings.wantsHelper() && own.IsSite(stored.DefinitionContent) {
		return next, credentials{}, false, errNoHelper()
	}
	if seen := settings.DefinitionChecksum; seen != "" && seen != checksumOf(stored) {
		taken, entered, err := s.approved(ctx, stored, next, settings)
		return taken, entered, true, err
	}
	read, err := readCopy(stored.DefinitionContent)
	if err != nil {
		return next, credentials{}, false, err
	}
	stored = withoutGoneSettings(stored, read)
	next.Definition = stored.Definition
	have, err := s.keptCredentials(stored, next, settings)
	if err != nil {
		return next, credentials{}, false, err
	}
	maps.DeleteFunc(have.secrets, func(name string, _ core.SecretText) bool { return settingOf(read, name) == nil })
	next, entered, err := enter(next, have, read, settings.Values)
	if err != nil {
		return next, credentials{}, false, err
	}
	if settings.UseHelper != nil {
		next.Definition.UsesHelper = *settings.UseHelper
	}
	connects := next.Definition.UsesHelper && !stored.Definition.UsesHelper || next.Address != stored.Address || !maps.Equal(next.Definition.Settings, stored.Definition.Settings) ||
		!maps.Equal(entered.secrets, have.secrets) || !slices.Equal(next.Definition.SecretNames, stored.Definition.SecretNames) ||
		opensRefusedHost(stored.IndexerSite, next) || len(entered.once) > 0
	if connects || !slices.Equal(next.Hosts, stored.Hosts) {
		next.Definition.Update = core.DefinitionUpdate{} // A newer definition can work now.
	}
	return next, entered, connects, err
}

// approved puts the definition of the set in use into the place of the copy, because the
// operator saw its form. At another origin they enter every secret again, also one that was an
// ordinary text before (SD-8 in spec 0007).
func (s *Service) approved(ctx context.Context, stored core.IndexerSiteRecord, next core.IndexerSite, settings Settings) (core.IndexerSite, credentials, error) {
	file, set, err := s.newerFile(ctx, stored)
	if errors.Is(err, core.ErrNotFound) || err == nil && settings.DefinitionChecksum != file.Checksum() {
		return next, credentials{}, core.ErrIndexerDefinitionChanged
	}
	if err != nil {
		return next, credentials{}, err
	}
	read, err := readCopy(file.Content)
	if err != nil || file.Problem != "" {
		return next, credentials{}, refusedDefinition("not_supported")
	}
	have, err := s.storedCredentials(stored)
	isMissing := isMissingCredentials(err)
	if err != nil && !isMissing {
		return next, credentials{}, err
	}
	// The form does not ask for a secret that the definition does not have.
	maps.DeleteFunc(have.secrets, func(name string, _ core.SecretText) bool { return settingOf(read, name) == nil })
	newer, _ := carried(withoutGoneSettings(stored, read), have, file, read)
	used := newer.site.Definition
	maps.DeleteFunc(used.Settings, func(name, value string) bool { return !validSetting(*settingOf(read, name), value) })
	// What was a secret before stays one, also when Bloom cannot open its value any more.
	used.SecretNames = slices.Concat(used.SecretNames, withoutGoneSettings(stored, read).Definition.SecretNames)
	slices.Sort(used.SecretNames)
	used.SecretNames = slices.Compact(used.SecretNames)
	if isMissing || !sameOrigin(stored.Address, next.Address) {
		if err := allEnteredAgain(used.SecretNames, settings.Values); err != nil {
			return next, credentials{}, err
		}
		newer.entered.secrets = nil
	}
	used.Version, used.Source, used.Update = set.Version, set.Address, core.DefinitionUpdate{}
	if settings.UseHelper != nil {
		used.UsesHelper = *settings.UseHelper
	}
	next.Definition = used
	return enter(next, newer.entered, read, settings.Values)
}

// withoutGoneSettings leaves out what a definition before asked for. It stays stored until
// somebody changes the site, so that the way back to that definition works.
func withoutGoneSettings(stored core.IndexerSiteRecord, read *definition.Definition) core.IndexerSiteRecord {
	used := *stored.Definition
	isGone := func(name string) bool { return settingOf(read, name) == nil }
	used.Settings, used.SecretNames = maps.Clone(used.Settings), slices.DeleteFunc(slices.Clone(used.SecretNames), isGone)
	maps.DeleteFunc(used.Settings, func(name, _ string) bool { return isGone(name) })
	stored.Definition = &used
	return stored
}

func settingOf(read *definition.Definition, name string) *definition.Setting {
	index := slices.IndexFunc(read.Settings, func(setting definition.Setting) bool { return setting.Name == name })
	if index < 0 {
		return nil
	}
	return &read.Settings[index]
}

// keptCredentials are the stored ones that the changed site goes on with. There are none at
// another origin, or when Bloom does not have them any more. Then the operator enters them.
func (s *Service) keptCredentials(stored core.IndexerSiteRecord, next core.IndexerSite, settings Settings) (credentials, error) {
	if sameOrigin(stored.Address, next.Address) {
		have, err := s.storedCredentials(stored)
		if !isMissingCredentials(err) {
			return have, err
		}
	}
	return credentials{content: stored.DefinitionContent}, allEnteredAgain(stored.Definition.SecretNames, settings.Values)
}

func isMissingCredentials(err error) bool {
	failed, ok := errors.AsType[*core.IndexerError](err)
	return ok && failed.Kind == core.IndexerMissingCredentials
}

// allEnteredAgain: a stored secret belongs to its origin, so it never goes to another one.
func allEnteredAgain(names []string, values map[string]*string) error {
	for _, name := range names {
		if value, ok := values[name]; !ok || value != nil && *value == "" {
			return &core.IndexerSiteFieldError{Field: "settings." + name, Code: "required"}
		}
	}
	return nil
}

func sameOrigin(one, other string) bool {
	before, beforeErr := outbound.Origin(one)
	after, afterErr := outbound.Origin(other)
	return beforeErr == nil && afterErr == nil && before == after
}

// Form returns what the operator entered fields for: the settings of the definition that the
// site keeps, or the ones of the newer one in the set in use. It returns ErrNotFound for a site
// with an API.
func (s *Service) Form(ctx context.Context, id string, newer bool) (sets.SiteForm, error) {
	stored, err := s.Store.GetIndexerSite(ctx, id)
	if err != nil {
		return sets.SiteForm{}, err
	}
	if stored.Definition == nil {
		return sets.SiteForm{}, core.ErrNotFound
	}
	file := core.SiteDefinition{SiteID: stored.Definition.ID, Format: stored.Definition.Format, Content: stored.DefinitionContent}
	if newer {
		if file, _, err = s.newerFile(ctx, stored); err != nil {
			return sets.SiteForm{}, err
		}
	}
	form := sets.FormOf(file)
	form.Settings = slices.Clone(form.Settings)
	for index := range form.Settings {
		if slices.Contains(stored.Definition.SecretNames, form.Settings[index].Name) {
			form.Settings[index].Type, form.Settings[index].Default = "password", "" // It was secret before, so it stays so.
		}
	}
	if _, err = readCopy(stored.DefinitionContent); isNeedsNewer(err) && form.Settings == nil {
		form.Problem = "It needs a newer version of Bloom"
	}
	return form, nil
}

// enter puts what the operator entered over what is stored. Nil takes a setting away. An
// empty secret keeps the stored one, as a form sends it. A setting that was secret before
// stays so, whatever the definition says now.
func enter(site core.IndexerSite, have credentials, read *definition.Definition, values map[string]*string) (core.IndexerSite, credentials, error) {
	used := *site.Definition
	used.Settings, have.secrets = maps.Clone(used.Settings), maps.Clone(have.secrets)
	if used.Settings == nil {
		used.Settings = map[string]string{}
	}
	have.once = map[string]core.SecretText{}
	if have.secrets == nil {
		have.secrets = map[string]core.SecretText{}
	}
	for _, name := range slices.Sorted(maps.Keys(values)) {
		value := values[name]
		setting := settingOf(read, name)
		if setting == nil || value != nil && !validSetting(*setting, *value) {
			return site, credentials{}, &core.IndexerSiteFieldError{Field: "settings." + name, Code: "invalid"}
		}
		secret := setting.Secret() || slices.Contains(site.Definition.SecretNames, name)
		switch {
		case secret && value == nil:
			delete(have.secrets, name)
		case secret && *value != "" && setting.OneTime():
			have.secrets[name] = core.SecretText{}
			have.once[name] = core.NewSecretText(*value)
		case secret && *value != "":
			have.secrets[name] = core.NewSecretText(*value)
		case secret:
		case value == nil:
			delete(used.Settings, name)
		default:
			used.Settings[name] = *value
		}
	}
	if len(have.once) == 0 && entersLasting(read, values) {
		maps.DeleteFunc(have.secrets, func(_ string, secret core.SecretText) bool { return secret == (core.SecretText{}) })
	}
	used.SecretNames = have.names()
	site.Definition = &used
	return site, have, nil
}

// entersLasting tells that somebody has entered a password. Without a code beside it, the account
// has no app any more.
func entersLasting(read *definition.Definition, values map[string]*string) bool {
	return slices.ContainsFunc(read.Settings, func(setting definition.Setting) bool {
		value := values[setting.Name]
		return value != nil && *value != "" && setting.Secret() && !setting.OneTime()
	})
}

func validSetting(setting definition.Setting, value string) bool {
	switch setting.Type {
	case "checkbox":
		return value == "true" || value == "false"
	case "select":
		return slices.ContainsFunc(setting.Options, func(option definition.Option) bool { return option.Value == value })
	case "text", "password":
		return len(value) <= maxSettingBytes && utf8.ValidString(value) && strings.IndexFunc(value, unicode.IsControl) < 0
	default: // The others only show a text.
		return false
	}
}
