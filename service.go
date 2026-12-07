package knowledgebase

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/str"
)

// CreateArticle stores a new article written by author: a unique slug from the title when Slug
// is empty, the configured visibility when Visibility is empty, version 1 in the history (when
// versioning is on) and its default-language version.
func CreateArticle(ctx context.Context, a Article, author Ref) (Article, error) {
	cfg := cfgOf(ctx)
	err := db.Transaction(ctx, func(ctx context.Context) error {
		if a.Slug == "" {
			slug, err := uniqueSlug(ctx, a.Title, model.Query[Article]())
			if err != nil {
				return err
			}
			a.Slug = slug
		}
		if a.Visibility == "" {
			a.Visibility = cfg.DefaultVisibility
		}
		a.AuthorType, a.AuthorID = author.Type, author.ID
		a.CurrentVersion = max(a.CurrentVersion, 1)
		if err := SaveArticle(ctx, &a); err != nil {
			return err
		}
		if !cfg.VersioningEnabled {
			return nil
		}
		return model.Create(ctx, &ArticleVersion{ArticleID: a.ID, VersionNumber: 1, Locale: optional(cfg.DefaultLocale),
			Title: a.Title, Content: a.Content, Excerpt: a.Excerpt, EditorType: author.Type, EditorID: author.ID,
			ChangeNotes: optional("Initial version")})
	})
	return a, err
}

// UpdateArticle saves an article the caller changed, records the next version in the history
// (when versioning is on) and, with flagOthersOutdated, flags every non-default version outdated.
func UpdateArticle(ctx context.Context, a *Article, editor Ref, changeNotes string, flagOthersOutdated bool) error {
	return db.Transaction(ctx, func(ctx context.Context) error {
		if err := SaveArticle(ctx, a); err != nil {
			return err
		}
		if cfgOf(ctx).VersioningEnabled {
			if err := addVersion(ctx, a, DefaultLocale(ctx), a.Title, a.Content, a.Excerpt, editor, changeNotes); err != nil {
				return err
			}
		}
		if flagOthersOutdated {
			if _, err := FlagOtherTranslationsOutdated(ctx, a.ID); err != nil {
				return err
			}
		}
		return model.Refresh(ctx, a)
	})
}

// UpdateArticleTranslation saves one language version the caller changed (see
// SaveArticleTranslation) and records the history entry for that language.
func UpdateArticleTranslation(ctx context.Context, a *Article, t *ArticleTranslation, editor Ref, changeNotes string) error {
	if t.ID == 0 || t.ArticleID != a.ID {
		return fmt.Errorf("knowledgebase: the article has no version in [%s]", t.Locale)
	}
	return db.Transaction(ctx, func(ctx context.Context) error {
		if err := SaveArticleTranslation(ctx, t); err != nil {
			return err
		}
		// Refresh first: the default-language version may have written the article row.
		if err := model.Refresh(ctx, a); err != nil {
			return err
		}
		if !cfgOf(ctx).VersioningEnabled {
			return nil
		}
		return addVersion(ctx, a, t.Locale, t.Title, t.Content, t.Excerpt, editor, changeNotes)
	})
}

func addVersion(ctx context.Context, a *Article, locale, title, content string, excerpt *string, editor Ref, notes string) error {
	next := a.CurrentVersion + 1
	err := model.Create(ctx, &ArticleVersion{ArticleID: a.ID, VersionNumber: next, Locale: &locale, Title: title,
		Content: content, Excerpt: excerpt, EditorType: editor.Type, EditorID: editor.ID, ChangeNotes: optional(notes)})
	if err != nil {
		return err
	}
	return model.Update(ctx, a, db.Values{"current_version": next})
}

// FlagOtherTranslationsOutdated marks every non-default version of an article outdated.
func FlagOtherTranslationsOutdated(ctx context.Context, articleID int64) (int64, error) {
	t := now(ctx)
	return model.Query[ArticleTranslation]().WhereEq("article_id", articleID).WhereNe("locale", DefaultLocale(ctx)).
		Update(ctx, db.Values{"is_outdated": true, "outdated_at": t})
}

// MarkUpToDate clears a version's outdated flag.
func MarkUpToDate(ctx context.Context, t *ArticleTranslation) error {
	return model.Update(ctx, t, db.Values{"is_outdated": false, "outdated_at": nil})
}

// OutdatedTranslations is the versions flagged outdated in a language.
func OutdatedTranslations(ctx context.Context, locale string) ([]ArticleTranslation, error) {
	return model.Query[ArticleTranslation]().WhereEq("locale", locale).WhereEq("is_outdated", true).Get(ctx)
}

// ArticleVersions is an article's history, oldest first.
func ArticleVersions(ctx context.Context, articleID int64) ([]ArticleVersion, error) {
	return model.Query[ArticleVersion]().WhereEq("article_id", articleID).OrderBy("version_number").Get(ctx)
}

// PublishArticle publishes an article (its default-language version follows).
func PublishArticle(ctx context.Context, a *Article) error {
	t := now(ctx)
	a.Status, a.PublishedAt = Published, &t
	return SaveArticle(ctx, a)
}

// ArchiveArticle archives an article (its default-language version becomes a draft).
func ArchiveArticle(ctx context.Context, a *Article) error {
	a.Status = Archived
	return SaveArticle(ctx, a)
}

// DeleteArticle soft-deletes an article; its assets stay.
func DeleteArticle(ctx context.Context, a *Article) error {
	return model.Update(ctx, a, db.Values{"deleted_at": now(ctx)})
}

// ForceDeleteArticle removes an article, its rows and its asset files.
func ForceDeleteArticle(ctx context.Context, a Article) error {
	if err := PurgeAssets(ctx, a); err != nil {
		return err
	}
	return model.Delete(ctx, &a)
}

// IncrementViewCount counts a view, unless view tracking is off.
func IncrementViewCount(ctx context.Context, a *Article) error {
	if !cfgOf(ctx).TrackViews {
		return nil
	}
	return model.Increment(ctx, a, "view_count", 1)
}

// CreateCategory stores a category, with a unique slug from the name when Slug is empty.
func CreateCategory(ctx context.Context, c Category) (Category, error) {
	if c.Slug == "" {
		slug, err := uniqueSlug(ctx, c.Name, model.Query[Category]())
		if err != nil {
			return c, err
		}
		c.Slug = slug
	}
	return c, SaveCategory(ctx, &c)
}

// DeleteCategory soft-deletes a category: it and its subtree stop being visible.
func DeleteCategory(ctx context.Context, c *Category) error {
	return model.Update(ctx, c, db.Values{"deleted_at": now(ctx)})
}

// CreateCollection stores a collection, with a unique slug from the name when Slug is empty.
func CreateCollection(ctx context.Context, c Collection) (Collection, error) {
	if c.Slug == "" {
		slug, err := uniqueSlug(ctx, c.Name, model.Query[Collection]())
		if err != nil {
			return c, err
		}
		c.Slug = slug
	}
	return c, SaveCollection(ctx, &c)
}

// ErrFeedbackDisabled is returned by AddFeedback when feedback is off.
var ErrFeedbackDisabled = errors.New("knowledgebase: feedback is disabled")

// AddFeedback records a "was this helpful?" answer (user may be nil) and bumps the counter.
func AddFeedback(ctx context.Context, a *Article, helpful bool, user *Ref, comment, ip string) (ArticleFeedback, error) {
	if !cfgOf(ctx).FeedbackEnabled {
		return ArticleFeedback{}, ErrFeedbackDisabled
	}
	f := ArticleFeedback{ArticleID: a.ID, IsHelpful: helpful, Comment: optional(comment), IPAddress: optional(ip)}
	if user != nil {
		f.UserType, f.UserID = &user.Type, &user.ID
	}
	err := db.Transaction(ctx, func(ctx context.Context) error {
		if err := model.Create(ctx, &f); err != nil {
			return err
		}
		counter := "not_helpful_count"
		if helpful {
			counter = "helpful_count"
		}
		return model.Increment(ctx, a, counter, 1)
	})
	return f, err
}

// AddToCollection appends an article (or puts it at sortOrder when given); an article is in a
// collection at most once.
func AddToCollection(ctx context.Context, collectionID, articleID int64, sortOrder *int) error {
	in := model.Query[CollectionArticle]().WhereEq("collection_id", collectionID)
	exists, err := in.WhereEq("article_id", articleID).Exists(ctx)
	if err != nil {
		return err
	}
	if exists {
		return fmt.Errorf("knowledgebase: article [%d] is already in the collection", articleID)
	}
	if sortOrder == nil {
		last, err := in.Max[*int](ctx, "sort_order")
		if err != nil {
			return err
		}
		next := 1
		if last != nil {
			next = *last + 1
		}
		sortOrder = &next
	}
	return model.Create(ctx, &CollectionArticle{CollectionID: collectionID, ArticleID: articleID, SortOrder: *sortOrder})
}

// RemoveFromCollection takes an article out of a collection.
func RemoveFromCollection(ctx context.Context, collectionID, articleID int64) error {
	_, err := model.Query[CollectionArticle]().WhereEq("collection_id", collectionID).WhereEq("article_id", articleID).Delete(ctx)
	return err
}

// ReorderCollection gives each listed article its position in the list.
func ReorderCollection(ctx context.Context, collectionID int64, articleIDs []int64) error {
	for position, id := range articleIDs {
		_, err := model.Query[CollectionArticle]().WhereEq("collection_id", collectionID).WhereEq("article_id", id).
			Update(ctx, db.Values{"sort_order": position})
		if err != nil {
			return err
		}
	}
	return nil
}

// CollectionArticleIDs is a collection's article ids in order.
func CollectionArticleIDs(ctx context.Context, collectionID int64) ([]int64, error) {
	return model.Query[CollectionArticle]().WhereEq("collection_id", collectionID).OrderBy("sort_order").OrderBy("id").
		Pluck[int64](ctx, "article_id")
}

// SearchOptions narrows Search. Without Audience, Visibility or IncludeInternal only publicly
// visible articles match.
type SearchOptions struct {
	// Locale searches that language's published versions (plus, under MissingFallback, the
	// default-language version of articles without one) and reports what was served.
	Locale string
	// Audience returns what that audience may read.
	Audience Audience
	// Visibility: Public, Customers (as Audience) or Internal (staff-only articles only).
	Visibility Audience
	// IncludeInternal returns every published article.
	IncludeInternal bool
	CategoryID      int64
	// Limit, 0 = the configured SearchResultsLimit.
	Limit int
}

// SearchResult is a matching article; with SearchOptions.Locale, also the language served and
// that version.
type SearchResult struct {
	Article      Article
	ServedLocale string
	Served       *ArticleTranslation
}

// Search matches title or content (LIKE, with % and _ taken literally), most viewed first.
func Search(ctx context.Context, query string, opts SearchOptions) ([]SearchResult, error) {
	articles, err := filterArticles(ctx, model.Query[Article](), opts)
	if err != nil {
		return nil, err
	}
	if opts.Locale == "" {
		found, err := matching(articles, query).OrderByDesc("view_count").Limit(limit(ctx, opts.Limit)).Get(ctx)
		results := make([]SearchResult, len(found))
		for i, a := range found {
			results[i] = SearchResult{Article: a}
		}
		return results, err
	}
	published := func() *model.Builder[ArticleTranslation] {
		return model.Query[ArticleTranslation]().WhereEq("status", TranslationPublished)
	}
	served := map[int64]string{}
	ids, err := matching(published().WhereEq("locale", opts.Locale).WhereIn("article_id", articles.Select("id")), query).
		Pluck[int64](ctx, "article_id")
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		served[id] = opts.Locale
	}
	if def := DefaultLocale(ctx); cfgOf(ctx).MissingTranslation == MissingFallback && opts.Locale != def {
		translated := published().WhereEq("locale", opts.Locale).Select("article_id")
		ids, err := matching(published().WhereEq("locale", def).WhereIn("article_id", articles.Select("id")).
			WhereNotIn("article_id", translated), query).Pluck[int64](ctx, "article_id")
		if err != nil {
			return nil, err
		}
		for _, id := range ids {
			served[id] = def
		}
	}
	if len(served) == 0 {
		return nil, nil
	}
	found, err := model.Query[Article]().WhereIn("id", mapKeys(served)).OrderByDesc("view_count").
		Limit(limit(ctx, opts.Limit)).Get(ctx)
	if err != nil {
		return nil, err
	}
	results := make([]SearchResult, len(found))
	for i, a := range found {
		t, _, err := ArticleTranslationFor(ctx, a.ID, served[a.ID])
		if err != nil {
			return nil, err
		}
		results[i] = SearchResult{Article: a, ServedLocale: served[a.ID], Served: &t}
	}
	return results, nil
}

func mapKeys(m map[int64]string) []int64 {
	keys := make([]int64, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

func filterArticles(ctx context.Context, q *model.Builder[Article], opts SearchOptions) (*model.Builder[Article], error) {
	if opts.CategoryID != 0 {
		q = q.WhereEq("category_id", opts.CategoryID)
	}
	switch {
	case opts.Audience != "":
		return VisibleArticles(ctx, q, opts.Audience)
	case opts.Visibility == Internal:
		return StaffOnlyArticles(ctx, q)
	case opts.Visibility != "":
		return VisibleArticles(ctx, q, opts.Visibility)
	case opts.IncludeInternal:
		return q.WhereNull("deleted_at").WhereEq("status", Published), nil
	}
	return VisibleArticles(ctx, q, Public)
}

// matching adds the title/content LIKE match to an article or translation query.
func matching[T any](q *model.Builder[T], query string) *model.Builder[T] {
	pattern := "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(query) + "%"
	return q.WhereGroup(func(g *model.Builder[T]) *model.Builder[T] {
		return g.WhereRaw("title LIKE ? ESCAPE ?", pattern, `\`).OrWhereRaw("content LIKE ? ESCAPE ?", pattern, `\`)
	})
}

// uniqueSlug slugs value (a uuid when that is empty) and appends -1, -2... until no row of the
// table (deleted ones included) has it.
func uniqueSlug[T any](ctx context.Context, value string, q *model.Builder[T]) (string, error) {
	base := str.Slug(value)
	if base == "" {
		base = str.UUID()
	}
	slug := base
	for i := 1; ; i++ {
		taken, err := q.WhereEq("slug", slug).Exists(ctx)
		if err != nil || !taken {
			return slug, err
		}
		slug = fmt.Sprintf("%s-%d", base, i)
	}
}
