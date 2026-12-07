package knowledgebase

import (
	"context"
	"slices"

	"go.laravel.com/model"
)

// Levels are the visibility values an audience may read: the public reads public, customers read
// public and customers, staff (Internal) read everything.
func Levels(audience Audience) []Audience {
	switch audience {
	case Customers:
		return []Audience{Public, Customers}
	case Internal:
		return []Audience{Public, Customers, Internal}
	}
	return []Audience{Public}
}

// CategoryIDsFor is the ids of the categories that are active, not deleted and carry a visibility
// the audience may read, and whose ancestors are all likewise. A missing parent or a parent
// cycle fails closed. Resolved from one query, so it works the same on every driver.
func CategoryIDsFor(ctx context.Context, audience Audience) ([]int64, error) {
	rows, err := model.Query[Category]().Get(ctx)
	if err != nil {
		return nil, err
	}
	levels := Levels(audience)
	byID := make(map[int64]*Category, len(rows))
	for i := range rows {
		byID[rows[i].ID] = &rows[i]
	}
	resolved := map[int64]bool{}
	for _, row := range rows {
		chain := map[int64]bool{}
		var walked []int64
		current, visible := row.ID, false
		for {
			if v, ok := resolved[current]; ok {
				visible = v
				break
			}
			c := byID[current]
			if c == nil || chain[current] {
				break
			}
			chain[current] = true
			walked = append(walked, current)
			if !slices.Contains(levels, c.Visibility) || !c.IsActive || c.DeletedAt != nil {
				break
			}
			if c.ParentID == nil {
				visible = true
				break
			}
			current = *c.ParentID
		}
		// Every category on the walked chain shares the outcome.
		for _, id := range walked {
			resolved[id] = visible
		}
	}
	var ids []int64
	for _, row := range rows {
		if resolved[row.ID] {
			ids = append(ids, row.ID)
		}
	}
	return ids, nil
}

// ArticleVisibleTo reports whether an article may be shown to an audience: published, not
// deleted, a visibility the audience may read, in a category the audience may read.
func ArticleVisibleTo(ctx context.Context, a Article, audience Audience) (bool, error) {
	if a.Status != Published || a.DeletedAt != nil || !slices.Contains(Levels(audience), a.Visibility) {
		return false, nil
	}
	ids, err := CategoryIDsFor(ctx, audience)
	return slices.Contains(ids, a.CategoryID), err
}

// CategoryVisibleTo reports whether a category may be shown to an audience.
func CategoryVisibleTo(ctx context.Context, c Category, audience Audience) (bool, error) {
	ids, err := CategoryIDsFor(ctx, audience)
	return slices.Contains(ids, c.ID), err
}

// Articles is the query of articles that are not deleted.
func Articles() *model.Builder[Article] { return model.Query[Article]().WhereNull("deleted_at") }

// VisibleArticles narrows an article query to what an audience may read (see ArticleVisibleTo).
func VisibleArticles(ctx context.Context, q *model.Builder[Article], audience Audience) (*model.Builder[Article], error) {
	ids, err := CategoryIDsFor(ctx, audience)
	if err != nil {
		return nil, err
	}
	return q.WhereNull("deleted_at").WhereEq("status", Published).
		WhereIn("visibility", Levels(audience)).WhereIn("category_id", ids), nil
}

// StaffOnlyArticles narrows an article query to published articles that are not publicly
// visible: with VisibleArticles(Public) it covers every published article exactly once.
func StaffOnlyArticles(ctx context.Context, q *model.Builder[Article]) (*model.Builder[Article], error) {
	ids, err := CategoryIDsFor(ctx, Public)
	if err != nil {
		return nil, err
	}
	return q.WhereNull("deleted_at").WhereEq("status", Published).
		WhereGroup(func(g *model.Builder[Article]) *model.Builder[Article] {
			return g.WhereNe("visibility", Public).OrWhereGroup(func(h *model.Builder[Article]) *model.Builder[Article] {
				return h.WhereNotIn("category_id", ids)
			})
		}), nil
}
