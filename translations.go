package knowledgebase

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/str"
)

// The default language is authoritative: an article, category or collection row mirrors its
// version in that language. Saving the row (SaveArticle, SaveCategory, SaveCollection) writes the
// authoritative version; saving the authoritative version (Save*Translation) writes the row.

// translationRow is what the shared translation guards need from a translation.
type translationRow interface {
	owner() (column string, id int64)
	key() int64
	locale() string
	slug() string
}

func (t *ArticleTranslation) owner() (string, int64)    { return "article_id", t.ArticleID }
func (t *ArticleTranslation) key() int64                { return t.ID }
func (t *ArticleTranslation) locale() string            { return t.Locale }
func (t *ArticleTranslation) slug() string              { return t.Slug }
func (t *CategoryTranslation) owner() (string, int64)   { return "category_id", t.CategoryID }
func (t *CategoryTranslation) key() int64               { return t.ID }
func (t *CategoryTranslation) locale() string           { return t.Locale }
func (t *CategoryTranslation) slug() string             { return t.Slug }
func (t *CollectionTranslation) owner() (string, int64) { return "collection_id", t.CollectionID }
func (t *CollectionTranslation) key() int64             { return t.ID }
func (t *CollectionTranslation) locale() string         { return t.Locale }
func (t *CollectionTranslation) slug() string           { return t.Slug }

// IsConfigured reports a configured locale.
func IsConfigured(ctx context.Context, locale string) bool {
	return slices.Contains(cfgOf(ctx).Locales, locale)
}

// DefaultLocale is the authoritative language.
func DefaultLocale(ctx context.Context) string { return cfgOf(ctx).DefaultLocale }

// guardTranslation rejects an unconfigured locale, a second version in a locale and a slug that
// belongs to another record in any language.
func guardTranslation[T any, P interface {
	*T
	translationRow
}](ctx context.Context, t P) error {
	locale := t.locale()
	if !IsConfigured(ctx, locale) {
		return fmt.Errorf("knowledgebase: locale [%s] is not configured", locale)
	}
	column, owner := t.owner()
	q := model.Query[T]().WhereEq(column, owner).WhereEq("locale", locale)
	if t.key() != 0 {
		q = q.WhereNe("id", t.key())
	}
	exists, err := q.Exists(ctx)
	if err != nil {
		return err
	}
	if exists {
		return fmt.Errorf("knowledgebase: a version in [%s] already exists for this record", locale)
	}
	return guardSlug[T](ctx, column, owner, t.slug())
}

// guardSlug rejects a slug some translation of another owner (any owner when owner is 0) has.
func guardSlug[T any](ctx context.Context, column string, owner int64, slug string) error {
	if slug == "" {
		return nil
	}
	q := model.Query[T]().WhereEq("slug", slug)
	if owner != 0 {
		q = q.WhereNe(column, owner)
	}
	taken, err := q.Exists(ctx)
	if err != nil {
		return err
	}
	if taken {
		return fmt.Errorf("knowledgebase: the slug [%s] already belongs to another record", slug)
	}
	return nil
}

func save[T any](ctx context.Context, m *T, id int64) error {
	if id == 0 {
		return model.Create(ctx, m)
	}
	return model.Save(ctx, m)
}

// translationOf is the version of an owner in a locale; ok is false when there is none.
func translationOf[T any](ctx context.Context, column string, owner int64, locale string) (T, bool, error) {
	t, err := model.Query[T]().WhereEq(column, owner).WhereEq("locale", locale).First(ctx)
	if db.IsNotFound(err) {
		return t, false, nil
	}
	return t, err == nil, err
}

// ArticleTranslationFor is an article's version in a locale; ok is false when there is none.
func ArticleTranslationFor(ctx context.Context, articleID int64, locale string) (ArticleTranslation, bool, error) {
	return translationOf[ArticleTranslation](ctx, "article_id", articleID, locale)
}

// CategoryTranslationFor is a category's version in a locale.
func CategoryTranslationFor(ctx context.Context, categoryID int64, locale string) (CategoryTranslation, bool, error) {
	return translationOf[CategoryTranslation](ctx, "category_id", categoryID, locale)
}

// CollectionTranslationFor is a collection's version in a locale.
func CollectionTranslationFor(ctx context.Context, collectionID int64, locale string) (CollectionTranslation, bool, error) {
	return translationOf[CollectionTranslation](ctx, "collection_id", collectionID, locale)
}

// SaveArticle creates or updates an article (a uuid is generated when empty) and writes its
// mirrored columns and status to its default-language version. A slug another article uses in
// any language is rejected.
func SaveArticle(ctx context.Context, a *Article) error {
	if err := guardSlug[ArticleTranslation](ctx, "article_id", a.ID, a.Slug); err != nil {
		return err
	}
	if a.UUID == "" {
		a.UUID = str.UUID()
	}
	return db.Transaction(ctx, func(ctx context.Context) error {
		if err := save(ctx, a, a.ID); err != nil {
			return err
		}
		t, _, err := ArticleTranslationFor(ctx, a.ID, DefaultLocale(ctx))
		if err != nil {
			return err
		}
		t.ArticleID, t.Locale = a.ID, DefaultLocale(ctx)
		t.Title, t.Slug, t.Content, t.Excerpt = a.Title, a.Slug, a.Content, a.Excerpt
		t.SEOTitle, t.SEODescription, t.SEOKeywords = a.SEOTitle, a.SEODescription, a.SEOKeywords
		t.Status = TranslationDraft
		if a.Status == Published {
			t.Status = TranslationPublished
		}
		return save(ctx, &t, t.ID)
	})
}

// SaveArticleTranslation creates or updates one language version of an article. It rejects an
// unconfigured locale, a second version in a locale and another record's slug; editing the
// content of an outdated version clears its outdated flag (unless the flag itself changed). Saving
// the default-language version writes the article's mirrored columns.
func SaveArticleTranslation(ctx context.Context, t *ArticleTranslation) error {
	if err := guardTranslation(ctx, t); err != nil {
		return err
	}
	if t.ID != 0 {
		stored, err := model.Find[ArticleTranslation](ctx, t.ID)
		if err != nil {
			return err
		}
		changed := stored.Title != t.Title || stored.Slug != t.Slug || stored.Content != t.Content ||
			deref(stored.Excerpt) != deref(t.Excerpt) || deref(stored.SEOTitle) != deref(t.SEOTitle) ||
			deref(stored.SEODescription) != deref(t.SEODescription) || deref(stored.SEOKeywords) != deref(t.SEOKeywords)
		if changed && stored.IsOutdated == t.IsOutdated {
			t.IsOutdated, t.OutdatedAt = false, nil
		}
	}
	return db.Transaction(ctx, func(ctx context.Context) error {
		if err := save(ctx, t, t.ID); err != nil {
			return err
		}
		if t.Locale != DefaultLocale(ctx) {
			return nil
		}
		_, err := model.Query[Article]().WhereEq("id", t.ArticleID).Update(ctx, db.Values{
			"title": t.Title, "slug": t.Slug, "content": t.Content, "excerpt": t.Excerpt,
			"seo_title": t.SEOTitle, "seo_description": t.SEODescription, "seo_keywords": t.SEOKeywords})
		return err
	})
}

// ErrAuthoritative is returned when deleting a default-language version.
var ErrAuthoritative = errors.New("knowledgebase: the authoritative version cannot be deleted")

// DeleteArticleTranslation deletes a non-default version of an article and the assets scoped to
// its language.
func DeleteArticleTranslation(ctx context.Context, t ArticleTranslation) error {
	if t.Locale == DefaultLocale(ctx) {
		return ErrAuthoritative
	}
	if err := model.Delete(ctx, &t); err != nil {
		return err
	}
	return DeleteAssetsForLocale(ctx, t.ArticleID, t.Locale)
}

// SaveCategory creates or updates a category and writes its default-language version.
func SaveCategory(ctx context.Context, c *Category) error {
	if err := guardSlug[CategoryTranslation](ctx, "category_id", c.ID, c.Slug); err != nil {
		return err
	}
	return db.Transaction(ctx, func(ctx context.Context) error {
		if err := save(ctx, c, c.ID); err != nil {
			return err
		}
		t, _, err := CategoryTranslationFor(ctx, c.ID, DefaultLocale(ctx))
		if err != nil {
			return err
		}
		t.CategoryID, t.Locale, t.Name, t.Slug, t.Description = c.ID, DefaultLocale(ctx), c.Name, c.Slug, c.Description
		return save(ctx, &t, t.ID)
	})
}

// SaveCategoryTranslation creates or updates one language version of a category (see
// SaveArticleTranslation; categories have no outdated flag).
func SaveCategoryTranslation(ctx context.Context, t *CategoryTranslation) error {
	if err := guardTranslation(ctx, t); err != nil {
		return err
	}
	return db.Transaction(ctx, func(ctx context.Context) error {
		if err := save(ctx, t, t.ID); err != nil || t.Locale != DefaultLocale(ctx) {
			return err
		}
		_, err := model.Query[Category]().WhereEq("id", t.CategoryID).
			Update(ctx, db.Values{"name": t.Name, "slug": t.Slug, "description": t.Description})
		return err
	})
}

// DeleteCategoryTranslation deletes a non-default version of a category.
func DeleteCategoryTranslation(ctx context.Context, t CategoryTranslation) error {
	if t.Locale == DefaultLocale(ctx) {
		return ErrAuthoritative
	}
	return model.Delete(ctx, &t)
}

// SaveCollection creates or updates a collection and writes its default-language version.
func SaveCollection(ctx context.Context, c *Collection) error {
	if err := guardSlug[CollectionTranslation](ctx, "collection_id", c.ID, c.Slug); err != nil {
		return err
	}
	return db.Transaction(ctx, func(ctx context.Context) error {
		if err := save(ctx, c, c.ID); err != nil {
			return err
		}
		t, _, err := CollectionTranslationFor(ctx, c.ID, DefaultLocale(ctx))
		if err != nil {
			return err
		}
		t.CollectionID, t.Locale, t.Name, t.Slug, t.Description = c.ID, DefaultLocale(ctx), c.Name, c.Slug, c.Description
		return save(ctx, &t, t.ID)
	})
}

// SaveCollectionTranslation creates or updates one language version of a collection.
func SaveCollectionTranslation(ctx context.Context, t *CollectionTranslation) error {
	if err := guardTranslation(ctx, t); err != nil {
		return err
	}
	return db.Transaction(ctx, func(ctx context.Context) error {
		if err := save(ctx, t, t.ID); err != nil || t.Locale != DefaultLocale(ctx) {
			return err
		}
		_, err := model.Query[Collection]().WhereEq("id", t.CollectionID).
			Update(ctx, db.Values{"name": t.Name, "slug": t.Slug, "description": t.Description})
		return err
	})
}

// DeleteCollectionTranslation deletes a non-default version of a collection.
func DeleteCollectionTranslation(ctx context.Context, t CollectionTranslation) error {
	if t.Locale == DefaultLocale(ctx) {
		return ErrAuthoritative
	}
	return model.Delete(ctx, &t)
}

// Resolved is what a reader gets: the record, the version served, the language it is in and
// that version's slug (redirect to it when it isn't the requested one).
type Resolved[M, T any] struct {
	Model       M
	Translation T
	Locale      string
	Slug        string
}

type (
	ResolvedArticle    = Resolved[Article, ArticleTranslation]
	ResolvedCategory   = Resolved[Category, CategoryTranslation]
	ResolvedCollection = Resolved[Collection, CollectionTranslation]
)

// ResolveArticle resolves an article the audience may read for a locale: its published version
// in that locale, else (under MissingFallback) its published default-language version; nil when
// nothing is served.
func ResolveArticle(ctx context.Context, a Article, locale string, audience Audience) (*ResolvedArticle, error) {
	if visible, err := ArticleVisibleTo(ctx, a, audience); err != nil || !visible {
		return nil, err
	}
	for _, candidate := range fallbackChain(ctx, locale) {
		t, ok, err := ArticleTranslationFor(ctx, a.ID, candidate)
		if err != nil {
			return nil, err
		}
		if ok && t.Status == TranslationPublished {
			return &ResolvedArticle{a, t, candidate, t.Slug}, nil
		}
	}
	return nil, nil
}

// ResolveCategory resolves a category the audience may read for a locale (categories have no
// per-language status).
func ResolveCategory(ctx context.Context, c Category, locale string, audience Audience) (*ResolvedCategory, error) {
	if visible, err := CategoryVisibleTo(ctx, c, audience); err != nil || !visible {
		return nil, err
	}
	for _, candidate := range fallbackChain(ctx, locale) {
		t, ok, err := CategoryTranslationFor(ctx, c.ID, candidate)
		if err != nil || ok {
			return &ResolvedCategory{c, t, candidate, t.Slug}, err
		}
	}
	return nil, nil
}

// ResolveCollection resolves an active, not deleted collection for a locale.
func ResolveCollection(ctx context.Context, c Collection, locale string) (*ResolvedCollection, error) {
	if !c.IsActive || c.DeletedAt != nil {
		return nil, nil
	}
	for _, candidate := range fallbackChain(ctx, locale) {
		t, ok, err := CollectionTranslationFor(ctx, c.ID, candidate)
		if err != nil || ok {
			return &ResolvedCollection{c, t, candidate, t.Slug}, err
		}
	}
	return nil, nil
}

// fallbackChain is the requested locale, then the default one under MissingFallback.
func fallbackChain(ctx context.Context, locale string) []string {
	if cfgOf(ctx).MissingTranslation == MissingHide || locale == DefaultLocale(ctx) {
		return []string{locale}
	}
	return []string{locale, DefaultLocale(ctx)}
}

// ResolveArticleBySlug finds the article owning a slug in any language and resolves it for the
// locale; nil when there is none or nothing is served.
func ResolveArticleBySlug(ctx context.Context, slug, locale string, audience Audience) (*ResolvedArticle, error) {
	t, err := model.Query[ArticleTranslation]().WhereEq("slug", slug).First(ctx)
	if err != nil {
		return nil, ignoreNotFound(err)
	}
	a, err := Articles().WhereEq("id", t.ArticleID).First(ctx)
	if err != nil {
		return nil, ignoreNotFound(err)
	}
	return ResolveArticle(ctx, a, locale, audience)
}

// ResolveCategoryBySlug finds the category owning a slug in any language and resolves it.
func ResolveCategoryBySlug(ctx context.Context, slug, locale string, audience Audience) (*ResolvedCategory, error) {
	t, err := model.Query[CategoryTranslation]().WhereEq("slug", slug).First(ctx)
	if err != nil {
		return nil, ignoreNotFound(err)
	}
	c, err := model.Find[Category](ctx, t.CategoryID)
	if err != nil {
		return nil, ignoreNotFound(err)
	}
	return ResolveCategory(ctx, c, locale, audience)
}

// ResolveCollectionBySlug finds the collection owning a slug in any language and resolves it.
func ResolveCollectionBySlug(ctx context.Context, slug, locale string) (*ResolvedCollection, error) {
	t, err := model.Query[CollectionTranslation]().WhereEq("slug", slug).First(ctx)
	if err != nil {
		return nil, ignoreNotFound(err)
	}
	c, err := model.Find[Collection](ctx, t.CollectionID)
	if err != nil {
		return nil, ignoreNotFound(err)
	}
	return ResolveCollection(ctx, c, locale)
}

func ignoreNotFound(err error) error {
	if db.IsNotFound(err) {
		return nil
	}
	return err
}

// Drift reports every article and category (deleted ones included) whose row differs from its
// default-language version, or that has none. Empty means in sync.
func Drift(ctx context.Context) ([]string, error) {
	locale := DefaultLocale(ctx)
	var lines []string
	articles, err := model.Query[Article]().OrderBy("id").Get(ctx)
	if err != nil {
		return nil, err
	}
	for _, a := range articles {
		t, ok, err := ArticleTranslationFor(ctx, a.ID, locale)
		if err != nil {
			return nil, err
		}
		if !ok {
			lines = append(lines, fmt.Sprintf("Article #%d has no authoritative version in [%s].", a.ID, locale))
			continue
		}
		lines = append(lines, differs(fmt.Sprintf("Article #%d [%s]", a.ID, locale), []field{
			{"title", a.Title, t.Title}, {"slug", a.Slug, t.Slug}, {"content", a.Content, t.Content},
			{"excerpt", val(a.Excerpt), val(t.Excerpt)}, {"seo_title", val(a.SEOTitle), val(t.SEOTitle)},
			{"seo_description", val(a.SEODescription), val(t.SEODescription)},
			{"seo_keywords", val(a.SEOKeywords), val(t.SEOKeywords)}})...)
	}
	categories, err := model.Query[Category]().OrderBy("id").Get(ctx)
	if err != nil {
		return nil, err
	}
	for _, c := range categories {
		t, ok, err := CategoryTranslationFor(ctx, c.ID, locale)
		if err != nil {
			return nil, err
		}
		if !ok {
			lines = append(lines, fmt.Sprintf("Category #%d has no version in [%s].", c.ID, locale))
			continue
		}
		lines = append(lines, differs(fmt.Sprintf("Category #%d [%s]", c.ID, locale), []field{
			{"name", c.Name, t.Name}, {"slug", c.Slug, t.Slug}, {"description", val(c.Description), val(t.Description)}})...)
	}
	return lines, nil
}

type field struct {
	name     string
	row, ver any
}

// val keeps NULL apart from "" (PHP compares strictly).
func val(s *string) any {
	if s == nil {
		return nil
	}
	return *s
}

func differs(prefix string, fields []field) []string {
	var lines []string
	for _, f := range fields {
		if f.row != f.ver {
			lines = append(lines, fmt.Sprintf("%s differs in [%s].", prefix, f.name))
		}
	}
	return lines
}
