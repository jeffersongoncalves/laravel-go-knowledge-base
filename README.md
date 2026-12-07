![Laravel Go Knowledge Base](banners/laravel-go-knowledge-base.png)

# Laravel Go Knowledge Base

[![Release](https://img.shields.io/github/v/release/jeffersongoncalves/laravel-go-knowledge-base?style=flat-square)](https://github.com/jeffersongoncalves/laravel-go-knowledge-base/releases)
[![Tests](https://img.shields.io/github/actions/workflow/status/jeffersongoncalves/laravel-go-knowledge-base/tests.yml?branch=main&label=tests&style=flat-square)](https://github.com/jeffersongoncalves/laravel-go-knowledge-base/actions/workflows/tests.yml)
[![License](https://img.shields.io/github/license/jeffersongoncalves/laravel-go-knowledge-base?style=flat-square)](LICENSE.md)

A multilingual knowledge base for [Laravel for Go](https://go.laravel.com): a category tree, articles with version history, feedback and related articles, curated collections, one version per configured language with the default language authoritative, a single visibility rule (public, customers, internal) that also covers the category tree, a help-center read API that resolves every page for a language and audience, and article images and files served through a route that checks the article's visibility on every request.

Go port of [jeffersongoncalves/laravel-knowledge-base](https://github.com/jeffersongoncalves/laravel-knowledge-base).

> Laravel for Go is in beta (0.x). This module follows it and may break with it until 1.0.

## Installation

```bash
go get github.com/jeffersongoncalves/laravel-go-knowledge-base
```

```go
import kb "github.com/jeffersongoncalves/laravel-go-knowledge-base"

laravel.Options{
	Packages: []laravel.Package{kb.New()},
}
```

The package adds the `kb_*` tables migration, the `kb:verify-translations` command and the asset route `GET /knowledge-base/assets/{asset}/{name?}` (no middleware group, named `knowledge-base.assets.show`). An invalid language setup stops startup.

| Env | Default | |
|---|---|---|
| `KB_LOCALES` | `en` | Comma separated languages |
| `KB_DEFAULT_LOCALE` | `en` | The authoritative language; must be in `KB_LOCALES` |
| `KB_MISSING_TRANSLATION` | `fallback` | `fallback` serves the default-language version, `hide` serves nothing |
| `KB_DEFAULT_VISIBILITY` | `public` | Of new articles: `public`, `customers` or `internal` |
| `KB_VERSIONING` / `KB_FEEDBACK` / `KB_TRACK_VIEWS` | `true` | |
| `KB_SEARCH_RESULTS_LIMIT` | `20` | |
| `KB_ATTACHMENTS_DISK` | `local` | Disk new assets are stored on |
| `KB_ATTACHMENTS_DIRECTORY` | `knowledge-base` | Every article gets `articles/{uuid}` under it |
| `KB_ATTACHMENTS_ROUTE` | `true` | `false` links to the disk's own URLs (the disk must be public) |
| `KB_ATTACHMENTS_ROUTE_PREFIX` | `knowledge-base/assets` | |
| `KB_ATTACHMENTS_SIGNED_URL_MINUTES` | `30` | Lifetime of signed URLs, rounded up to the end of the hour |
| `KB_ATTACHMENTS_CACHE_MAX_AGE` | `3600` | `Cache-Control` of public assets |
| `KB_ATTACHMENTS_IMAGES_MAX_SIZE` / `KB_ATTACHMENTS_FILES_MAX_SIZE` | `5120` / `10240` | Kilobytes |

Accepted types (`Config.ImageTypes`, `Config.FileTypes`, detected from the contents) default to JPEG, PNG and WebP images and PDF files. Pass `kb.New(func(cfg *kb.Config) { ... })` to change anything after the env.

## Content and languages

The article (category, collection) row mirrors its version in the default language. Write through the package functions, which keep both sides in sync:

```go
cat, err := kb.CreateCategory(ctx, kb.Category{Name: "Guides"}) // slug "guides"
a, err := kb.CreateArticle(ctx, kb.Article{Title: "Install", Content: html, CategoryID: cat.ID},
	kb.Ref{Type: "users", ID: user.ID}) // draft, version 1, its "en" version
err = kb.PublishArticle(ctx, &a) // the "en" version follows the status

err = kb.SaveArticleTranslation(ctx, &kb.ArticleTranslation{ArticleID: a.ID, Locale: "de",
	Title: "Installation", Slug: "installation", Content: deHTML, Status: kb.TranslationPublished})

a.Content = newHTML
err = kb.UpdateArticle(ctx, &a, editor, "Rewrote step 2", true) // version 2, "de" flagged outdated
err = kb.UpdateArticleTranslation(ctx, &a, &de, editor, "")     // version 3 in "de", outdated cleared
```

A version in an unconfigured language, a second version in a language and a slug another record has in any language are rejected; the default-language version can't be deleted (`kb.ErrAuthoritative`). Also: `SaveArticle`, `ArchiveArticle`, `DeleteArticle` (soft), `ForceDeleteArticle` (removes the asset files too), `IncrementViewCount`, `AddFeedback`, `OutdatedTranslations`, `MarkUpToDate`, `ArticleVersions`, `SaveCategory`/`SaveCategoryTranslation`, `CreateCollection`, `AddToCollection`, `ReorderCollection` and `Drift` (what `kb:verify-translations` reports).

## Visibility and the help center

An article is visible to an audience when it is published, not deleted, its visibility is one the audience reads (the public reads `public`, customers also `customers`, staff everything) and its category and every ancestor are active, not deleted and readable by the audience. Who is a customer is your app's decision: pass the audience in.

```go
roots, err := kb.HelpCategories(ctx, "de", kb.Public) // tree with article counts
page, err := kb.HelpArticle(ctx, slug, "de", kb.Customers)
if page == nil { /* 404 */ }
if page.RedirectSlug != "" { /* redirect to the served version's slug */ }
// page.Locale, page.IsFallback, page.Translation, page.Alternates, page.Breadcrumb, page.Related

cat, err := kb.HelpCategory(ctx, slug, locale, kb.Public)
col, err := kb.HelpCollection(ctx, slug, locale, kb.Public)
results, err := kb.HelpSearch(ctx, "install", "de", 0, kb.Public) // results[i].ServedLocale, .Served
```

Building blocks: `ResolveArticle`/`ResolveCategory`/`ResolveCollection` (and `...BySlug`), `CategoryIDsFor`, `ArticleVisibleTo`, `VisibleArticles(ctx, query, audience)`, `StaffOnlyArticles` and `Search` with `SearchOptions{Locale, Audience, Visibility, IncludeInternal, CategoryID, Limit}`.

## Images and files

```go
asset, err := kb.StoreAsset(ctx, a, "diagram.png", data, kb.Image, "") // "" or the default = shared; "de" = de only
html, err := kb.ResolveAssets(ctx, a.Content, a, true)
```

Content refers to an asset by its uuid (`<img data-id="...">`, `<a data-kb-asset="...">`) or by its path; `ResolveAssets` points every reference at the asset's current URL: a plain route URL for a publicly visible article, a temporary signed one otherwise. For readers (`true`), images of deleted assets are dropped and links to them become plain text. The route serves an asset to anyone only while its article is publicly visible, with a valid signature otherwise, and answers `404` for everything else (`nosniff`, a sandboxed CSP for SVG). Also: `AssetURL`, `AssetUsage`, `BrokenReferences`, `DeleteAsset`, `DeleteAssetsForLocale` (run by `DeleteArticleTranslation`) and `PurgeAssets`.

## Differences from the PHP package

Errors come back as `error` where PHP returns `null` or throws; a "not found" read returns `nil, nil`.

- Swappable model classes, `table_prefix` (tables are always `kb_*`) and the model contracts: Go structs are fixed types.
- The `ArticleCreated`, `ArticlePublished` and `ArticleFeedbackReceived` events.
- Model events: the mirror and the guards run in the package's `Save*` functions, so writes through `model.Create`/`model.Save` directly skip them.
- Native full-text search on MySQL/PostgreSQL (and `search_languages`): search is `LIKE` on every driver.
- The `kb:prune-assets` and `kb:move-assets` commands, and per-route middleware on the asset route.
- Translations of the enum labels (`lang/`) and the Laravel Boost guidelines.
- The upgrade migrations (`source_locale` backfill and removal): the Go migration creates the final schema.
- Resolving an article without any visibility check (PHP's `publicOnly: false`): pass `kb.Internal`.

## Testing

```bash
go test ./...
```

## License

The MIT License (MIT). See [LICENSE](LICENSE.md).
