package knowledgebase

import (
	"context"
	"slices"

	"go.laravel.com/db"
	"go.laravel.com/model"
)

// The help-center read API: every function serves one audience (Public, or what the app passes
// for a signed-in reader) and goes through the visibility rule and the translation resolver, so
// anything the audience may not read is not found, never partially.

// CategoryNode is a category of the tree resolved for a language, with its number of articles the
// audience may read and its readable children.
type CategoryNode struct {
	ResolvedCategory
	Name          string
	ArticlesCount int
	Children      []*CategoryNode
}

// CategoryPage is a category with its readable children and articles.
type CategoryPage struct {
	ResolvedCategory
	Name string
	// RedirectSlug is the served slug when it isn't the requested one ("" otherwise).
	RedirectSlug string
	Children     []*CategoryNode
	Articles     []ResolvedArticle
}

// ArticlePage is an article with the served language, the redirect slug, the languages it can be
// read in (locale => slug), its category breadcrumb (root first) and its readable related articles.
type ArticlePage struct {
	ResolvedArticle
	IsFallback   bool
	RedirectSlug string
	Alternates   map[string]string
	Breadcrumb   []ResolvedCategory
	Related      []ResolvedArticle
}

// CollectionPage is an active collection with its readable articles in order.
type CollectionPage struct {
	ResolvedCollection
	IsFallback   bool
	RedirectSlug string
	Articles     []ResolvedArticle
}

// HelpCategories is the category tree the audience may read in a language.
func HelpCategories(ctx context.Context, locale string, audience Audience) ([]*CategoryNode, error) {
	roots, _, err := categoryIndex(ctx, locale, audience)
	return roots, err
}

// HelpCategory is a category by slug (any language) with its children and articles; nil when the
// audience may not read it.
func HelpCategory(ctx context.Context, slug, locale string, audience Audience) (*CategoryPage, error) {
	resolved, err := ResolveCategoryBySlug(ctx, slug, locale, audience)
	if err != nil || resolved == nil {
		return nil, err
	}
	_, flat, err := categoryIndex(ctx, locale, audience)
	if err != nil {
		return nil, err
	}
	page := &CategoryPage{ResolvedCategory: *resolved, Name: resolved.Translation.Name, RedirectSlug: redirect(resolved.Slug, slug)}
	if node := flat[resolved.Model.ID]; node != nil {
		page.Children = node.Children
	}
	q, err := VisibleArticles(ctx, model.Query[Article]().WhereEq("category_id", resolved.Model.ID), audience)
	if err != nil {
		return nil, err
	}
	articles, err := q.OrderBy("sort_order").OrderByDesc("created_at").Get(ctx)
	if err != nil {
		return nil, err
	}
	page.Articles, err = resolveArticles(ctx, articles, locale, audience)
	return page, err
}

// HelpArticle is an article by slug (any language); nil when the audience may not read it.
func HelpArticle(ctx context.Context, slug, locale string, audience Audience) (*ArticlePage, error) {
	resolved, err := ResolveArticleBySlug(ctx, slug, locale, audience)
	if err != nil || resolved == nil {
		return nil, err
	}
	page := &ArticlePage{ResolvedArticle: *resolved, IsFallback: resolved.Locale != locale,
		RedirectSlug: redirect(resolved.Slug, slug), Alternates: map[string]string{}}
	for _, candidate := range cfgOf(ctx).Locales {
		item, err := ResolveArticle(ctx, resolved.Model, candidate, audience)
		if err != nil {
			return nil, err
		}
		if item != nil && item.Locale == candidate {
			page.Alternates[candidate] = item.Slug
		}
	}
	// Breadcrumb: walk up the parents, stopping on a cycle.
	seen := map[int64]bool{}
	for id := &resolved.Model.CategoryID; id != nil && !seen[*id]; {
		seen[*id] = true
		category, err := model.Find[Category](ctx, *id)
		if db.IsNotFound(err) || err == nil && category.DeletedAt != nil {
			break
		}
		if err != nil {
			return nil, err
		}
		item, err := ResolveCategory(ctx, category, locale, audience)
		if err != nil {
			return nil, err
		}
		if item != nil {
			page.Breadcrumb = append([]ResolvedCategory{*item}, page.Breadcrumb...)
		}
		id = category.ParentID
	}
	relations, err := model.Query[ArticleRelation]().WhereEq("article_id", resolved.Model.ID).OrderBy("sort_order").
		Pluck[int64](ctx, "related_article_id")
	if err != nil {
		return nil, err
	}
	page.Related, err = articlesInOrder(ctx, relations, locale, audience)
	return page, err
}

// HelpCollection is an active collection by slug (any language); nil when there is none.
func HelpCollection(ctx context.Context, slug, locale string, audience Audience) (*CollectionPage, error) {
	resolved, err := ResolveCollectionBySlug(ctx, slug, locale)
	if err != nil || resolved == nil {
		return nil, err
	}
	ids, err := CollectionArticleIDs(ctx, resolved.Model.ID)
	if err != nil {
		return nil, err
	}
	page := &CollectionPage{ResolvedCollection: *resolved, IsFallback: resolved.Locale != locale,
		RedirectSlug: redirect(resolved.Slug, slug)}
	page.Articles, err = articlesInOrder(ctx, ids, locale, audience)
	return page, err
}

// HelpSearch searches one language for what the audience may read (limit 0 = configured).
func HelpSearch(ctx context.Context, query, locale string, limit int, audience Audience) ([]SearchResult, error) {
	return Search(ctx, query, SearchOptions{Locale: locale, Audience: audience, Limit: limit})
}

func redirect(served, requested string) string {
	if served != requested {
		return served
	}
	return ""
}

// categoryIndex is the readable tree plus every node by category id.
func categoryIndex(ctx context.Context, locale string, audience Audience) ([]*CategoryNode, map[int64]*CategoryNode, error) {
	ids, err := CategoryIDsFor(ctx, audience)
	if err != nil {
		return nil, nil, err
	}
	categories, err := model.Query[Category]().WhereIn("id", ids).OrderBy("sort_order").OrderBy("id").Get(ctx)
	if err != nil {
		return nil, nil, err
	}
	counts, err := articleCounts(ctx, locale, audience)
	if err != nil {
		return nil, nil, err
	}
	flat := map[int64]*CategoryNode{}
	var order []*CategoryNode
	for _, c := range categories {
		item, err := ResolveCategory(ctx, c, locale, audience)
		if err != nil {
			return nil, nil, err
		}
		if item == nil {
			continue
		}
		node := &CategoryNode{ResolvedCategory: *item, Name: item.Translation.Name, ArticlesCount: counts[c.ID]}
		flat[c.ID] = node
		order = append(order, node)
	}
	var roots []*CategoryNode
	for _, node := range order {
		if parent := node.Model.ParentID; parent != nil && flat[*parent] != nil {
			flat[*parent].Children = append(flat[*parent].Children, node)
		} else {
			roots = append(roots, node)
		}
	}
	return roots, flat, nil
}

// articleCounts is the number of readable articles directly in each category that a reader of
// the language gets (under MissingHide only those with a published version in it).
func articleCounts(ctx context.Context, locale string, audience Audience) (map[int64]int, error) {
	q, err := VisibleArticles(ctx, model.Query[Article](), audience)
	if err != nil {
		return nil, err
	}
	if cfgOf(ctx).MissingTranslation == MissingHide {
		q = q.WhereIn("id", model.Query[ArticleTranslation]().WhereEq("locale", locale).
			WhereEq("status", TranslationPublished).Select("article_id"))
	}
	categoryIDs, err := q.Pluck[int64](ctx, "category_id")
	counts := map[int64]int{}
	for _, id := range categoryIDs {
		counts[id]++
	}
	return counts, err
}

// articlesInOrder resolves the readable articles among ids, keeping the order of ids.
func articlesInOrder(ctx context.Context, ids []int64, locale string, audience Audience) ([]ResolvedArticle, error) {
	q, err := VisibleArticles(ctx, model.Query[Article]().WhereIn("id", ids), audience)
	if err != nil {
		return nil, err
	}
	articles, err := q.Get(ctx)
	if err != nil {
		return nil, err
	}
	slices.SortStableFunc(articles, func(a, b Article) int {
		return slices.Index(ids, a.ID) - slices.Index(ids, b.ID)
	})
	return resolveArticles(ctx, articles, locale, audience)
}

func resolveArticles(ctx context.Context, articles []Article, locale string, audience Audience) ([]ResolvedArticle, error) {
	var resolved []ResolvedArticle
	for _, a := range articles {
		item, err := ResolveArticle(ctx, a, locale, audience)
		if err != nil {
			return nil, err
		}
		if item != nil {
			resolved = append(resolved, *item)
		}
	}
	return resolved, nil
}
