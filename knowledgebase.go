// Package knowledgebase is a multilingual knowledge base for Laravel for Go: categories (a tree),
// articles with version history, feedback and related articles, curated collections, one
// version per configured language with the default language authoritative, a single visibility
// rule (public, customers, internal) that also covers the category tree, a help-center read API
// that resolves every page for a language and audience, and article images and files served
// through a route that checks the article's visibility on every request.
package knowledgebase

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/console"
	"go.laravel.com/date"
	"go.laravel.com/routing"
)

// ArticleStatus is an article's publishing state.
type ArticleStatus string

const (
	Draft     ArticleStatus = "draft"
	Published ArticleStatus = "published"
	Archived  ArticleStatus = "archived"
)

// Audience is both an article's (or category's) visibility and who reads: the public, signed-in
// customers or staff. Who counts as a customer is the app's decision.
type Audience string

const (
	Public    Audience = "public"
	Customers Audience = "customers"
	Internal  Audience = "internal"
)

// TranslationStatus is the state of one language version of an article.
type TranslationStatus string

const (
	TranslationDraft     TranslationStatus = "draft"
	TranslationPublished TranslationStatus = "published"
)

// AssetKind tells images from files.
type AssetKind string

const (
	Image AssetKind = "image"
	File  AssetKind = "file"
)

// MissingTranslation values: what a reader gets when a language has no readable version.
const (
	MissingFallback = "fallback" // the authoritative (default-language) version
	MissingHide     = "hide"     // nothing
)

// AssetRoute is the name of the route that serves article assets.
const AssetRoute = "knowledge-base.assets.show"

// Ref points at a row of another model (author, editor, user): its morph type and key.
type Ref struct {
	Type string
	ID   int64
}

// Config is the package config, read from KB_* env vars.
type Config struct {
	// Locales (KB_LOCALES, comma separated), default ["en"].
	Locales []string
	// DefaultLocale (KB_DEFAULT_LOCALE), default "en": the authoritative language; must be in Locales.
	DefaultLocale string
	// MissingTranslation (KB_MISSING_TRANSLATION): MissingFallback (default) or MissingHide.
	MissingTranslation string
	// DefaultVisibility (KB_DEFAULT_VISIBILITY) of new articles, default Public.
	DefaultVisibility Audience
	// VersioningEnabled (KB_VERSIONING), FeedbackEnabled (KB_FEEDBACK), TrackViews (KB_TRACK_VIEWS): default true.
	VersioningEnabled, FeedbackEnabled, TrackViews bool
	// SearchResultsLimit (KB_SEARCH_RESULTS_LIMIT), default 20.
	SearchResultsLimit int
	// Disk (KB_ATTACHMENTS_DISK) new assets are stored on, default "local".
	Disk string
	// Directory (KB_ATTACHMENTS_DIRECTORY) under which every article gets articles/{uuid}, default "knowledge-base".
	Directory string
	// Route (KB_ATTACHMENTS_ROUTE), default true: serve assets through GET /{RoutePrefix}/{asset}/{name?}.
	// Off: links use the disk's own URLs (the disk must then be public).
	Route bool
	// RoutePrefix (KB_ATTACHMENTS_ROUTE_PREFIX), default "knowledge-base/assets".
	RoutePrefix string
	// SignedURLMinutes (KB_ATTACHMENTS_SIGNED_URL_MINUTES), default 30, rounded up to the end of the hour.
	SignedURLMinutes int
	// CacheMaxAge (KB_ATTACHMENTS_CACHE_MAX_AGE) in seconds for public assets, default 3600.
	CacheMaxAge int
	// ImageTypes / FileTypes are the accepted MIME types (detected from the contents).
	ImageTypes, FileTypes []string
	// ImageMaxSize (KB_ATTACHMENTS_IMAGES_MAX_SIZE, default 5120) / FileMaxSize (KB_ATTACHMENTS_FILES_MAX_SIZE,
	// default 10240) in kilobytes; 0 = no limit.
	ImageMaxSize, FileMaxSize int
}

// DefaultConfig is the config without env vars.
func DefaultConfig() Config {
	return Config{Locales: []string{"en"}, DefaultLocale: "en", MissingTranslation: MissingFallback,
		DefaultVisibility: Public, VersioningEnabled: true, FeedbackEnabled: true, TrackViews: true,
		SearchResultsLimit: 20, Disk: "local", Directory: "knowledge-base", Route: true,
		RoutePrefix: "knowledge-base/assets", SignedURLMinutes: 30, CacheMaxAge: 3600,
		ImageTypes: []string{"image/jpeg", "image/png", "image/webp"}, FileTypes: []string{"application/pdf"},
		ImageMaxSize: 5120, FileMaxSize: 10240}
}

// Validate rejects a default locale outside Locales and an unknown MissingTranslation.
func (c Config) Validate() error {
	if !slices.Contains(c.Locales, c.DefaultLocale) {
		return fmt.Errorf("knowledgebase: default locale [%s] is not part of the configured locales [%s]",
			c.DefaultLocale, strings.Join(c.Locales, ", "))
	}
	if c.MissingTranslation != MissingFallback && c.MissingTranslation != MissingHide {
		return fmt.Errorf("knowledgebase: unknown missing translation [%s]; expected 'fallback' or 'hide'", c.MissingTranslation)
	}
	return nil
}

// Package registers the migration, the asset route and kb:verify-translations.
type Package struct {
	configure []func(cfg *Config)
	config    Config
}

// New returns the package. configure runs after the env vars.
func New(configure ...func(cfg *Config)) *Package {
	p := &Package{configure: configure, config: DefaultConfig()}
	for _, c := range configure {
		c(&p.config)
	}
	return p
}

// Register reads KB_*, validates the languages (an invalid setup stops startup) and adds the
// services, the migration, the command and, unless KB_ATTACHMENTS_ROUTE=false, the asset route.
func (p *Package) Register(app *laravel.Registrar) error {
	env := app.Env()
	cfg := DefaultConfig()
	if locales := splitList(env.String("KB_LOCALES", "")); len(locales) > 0 {
		cfg.Locales = locales
	}
	cfg.DefaultLocale = env.String("KB_DEFAULT_LOCALE", cfg.DefaultLocale)
	cfg.MissingTranslation = env.String("KB_MISSING_TRANSLATION", cfg.MissingTranslation)
	cfg.DefaultVisibility = Audience(env.String("KB_DEFAULT_VISIBILITY", string(cfg.DefaultVisibility)))
	cfg.VersioningEnabled = env.Bool("KB_VERSIONING", cfg.VersioningEnabled)
	cfg.FeedbackEnabled = env.Bool("KB_FEEDBACK", cfg.FeedbackEnabled)
	cfg.TrackViews = env.Bool("KB_TRACK_VIEWS", cfg.TrackViews)
	cfg.SearchResultsLimit = env.Int("KB_SEARCH_RESULTS_LIMIT", cfg.SearchResultsLimit)
	cfg.Disk = env.String("KB_ATTACHMENTS_DISK", cfg.Disk)
	cfg.Directory = env.String("KB_ATTACHMENTS_DIRECTORY", cfg.Directory)
	cfg.Route = env.Bool("KB_ATTACHMENTS_ROUTE", cfg.Route)
	cfg.RoutePrefix = env.String("KB_ATTACHMENTS_ROUTE_PREFIX", cfg.RoutePrefix)
	cfg.SignedURLMinutes = env.Int("KB_ATTACHMENTS_SIGNED_URL_MINUTES", cfg.SignedURLMinutes)
	cfg.CacheMaxAge = env.Int("KB_ATTACHMENTS_CACHE_MAX_AGE", cfg.CacheMaxAge)
	cfg.ImageMaxSize = env.Int("KB_ATTACHMENTS_IMAGES_MAX_SIZE", cfg.ImageMaxSize)
	cfg.FileMaxSize = env.Int("KB_ATTACHMENTS_FILES_MAX_SIZE", cfg.FileMaxSize)
	for _, c := range p.configure {
		c(&cfg)
	}
	if err := cfg.Validate(); err != nil {
		return err
	}
	p.config = cfg
	app.Services(p)
	app.Migrations(Migrations...)
	app.Commands(&VerifyTranslationsCommand{})
	if prefix := strings.Trim(cfg.RoutePrefix, "/"); cfg.Route && prefix != "" {
		app.Bare(func(route *routing.Router, _ *config.Config) {
			route.Get("/"+prefix+"/{asset}/{name?}", p.ServeAsset).Where("asset", routing.UUID).Name(AssetRoute)
		})
	}
	return nil
}

// From resolves the registered service.
func From(ctx context.Context) *Package { return laravel.ServicesOf[*Package](ctx) }

// Config is the resolved config.
func (p *Package) Config() Config { return p.config }

func cfgOf(ctx context.Context) Config { return From(ctx).config }

// VerifyTranslationsCommand is kb:verify-translations: lists every Drift line and fails when
// there is one.
type VerifyTranslationsCommand struct{}

func (*VerifyTranslationsCommand) Name() string { return "kb:verify-translations" }
func (*VerifyTranslationsCommand) Description() string {
	return "Check that every article and category matches its default-language version"
}
func (*VerifyTranslationsCommand) Run(ctx context.Context, out *console.Console) error {
	drift, err := Drift(ctx)
	if err != nil {
		return err
	}
	if len(drift) == 0 {
		out.Info("All translations are in sync.")
		return nil
	}
	for _, line := range drift {
		out.Error(line)
	}
	return fmt.Errorf("%d drift(s) found", len(drift))
}

func splitList(s string) []string {
	var out []string
	for part := range strings.SplitSeq(s, ",") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

func now(ctx context.Context) time.Time { return date.Now(ctx).UTC() }

func optional(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// limit is the given limit, or the configured search limit when it is 0.
func limit(ctx context.Context, n int) int { return cmp.Or(n, cfgOf(ctx).SearchResultsLimit) }
