package knowledgebase

import (
	"context"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/schema"
)

// Category is a node of the category tree. Its Name, Slug and Description mirror its version in
// the default language; write it with SaveCategory.
type Category struct {
	ID          int64    `json:"id"`
	ParentID    *int64   `json:"parent_id"`
	Name        string   `json:"name"`
	Slug        string   `json:"slug"`
	Description *string  `json:"description"`
	Icon        *string  `json:"icon"`
	Visibility  Audience `json:"visibility" db:",default"`
	// IsActive defaults to true on create (to create an inactive one, create then save).
	IsActive  bool       `json:"is_active" db:",default"`
	SortOrder int        `json:"sort_order"`
	CreatedAt time.Time  `json:"created_at"`
	UpdatedAt time.Time  `json:"updated_at"`
	DeletedAt *time.Time `json:"deleted_at"`
}

func (Category) TableName() string { return "kb_categories" }

// CategoryTranslation is one language version of a category.
type CategoryTranslation struct {
	ID          int64     `json:"id"`
	CategoryID  int64     `json:"category_id"`
	Locale      string    `json:"locale"`
	Name        string    `json:"name"`
	Slug        string    `json:"slug"`
	Description *string   `json:"description"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

func (CategoryTranslation) TableName() string { return "kb_category_translations" }

// Article is an article. Its content columns mirror its version in the default language and its
// status decides that version's status; write it with SaveArticle (or the service functions).
type Article struct {
	ID              int64                    `json:"id"`
	UUID            string                   `json:"uuid" db:"uuid"`
	CategoryID      int64                    `json:"category_id"`
	Title           string                   `json:"title"`
	Slug            string                   `json:"slug"`
	Content         string                   `json:"content"`
	Excerpt         *string                  `json:"excerpt"`
	AuthorType      string                   `json:"author_type"`
	AuthorID        int64                    `json:"author_id"`
	Status          ArticleStatus            `json:"status" db:",default"`
	Visibility      Audience                 `json:"visibility" db:",default"`
	SEOTitle        *string                  `json:"seo_title" db:"seo_title"`
	SEODescription  *string                  `json:"seo_description" db:"seo_description"`
	SEOKeywords     *string                  `json:"seo_keywords" db:"seo_keywords"`
	ViewCount       int64                    `json:"view_count"`
	HelpfulCount    int64                    `json:"helpful_count"`
	NotHelpfulCount int64                    `json:"not_helpful_count"`
	PublishedAt     *time.Time               `json:"published_at"`
	CurrentVersion  int                      `json:"current_version" db:",default"`
	SortOrder       int                      `json:"sort_order"`
	Metadata        *db.JSON[map[string]any] `json:"metadata"`
	CreatedAt       time.Time                `json:"created_at"`
	UpdatedAt       time.Time                `json:"updated_at"`
	DeletedAt       *time.Time               `json:"deleted_at"`
}

func (Article) TableName() string { return "kb_articles" }

// ArticleTranslation is one language version of an article.
type ArticleTranslation struct {
	ID             int64             `json:"id"`
	ArticleID      int64             `json:"article_id"`
	Locale         string            `json:"locale"`
	Title          string            `json:"title"`
	Slug           string            `json:"slug"`
	Content        string            `json:"content"`
	Excerpt        *string           `json:"excerpt"`
	SEOTitle       *string           `json:"seo_title" db:"seo_title"`
	SEODescription *string           `json:"seo_description" db:"seo_description"`
	SEOKeywords    *string           `json:"seo_keywords" db:"seo_keywords"`
	Status         TranslationStatus `json:"status" db:",default"`
	PublishedAt    *time.Time        `json:"published_at"`
	IsOutdated     bool              `json:"is_outdated"`
	OutdatedAt     *time.Time        `json:"outdated_at"`
	CreatedAt      time.Time         `json:"created_at"`
	UpdatedAt      time.Time         `json:"updated_at"`
}

func (ArticleTranslation) TableName() string { return "kb_article_translations" }

// ArticleVersion is one history entry of an article, in one language.
type ArticleVersion struct {
	ID            int64     `json:"id"`
	ArticleID     int64     `json:"article_id"`
	VersionNumber int       `json:"version_number"`
	Locale        *string   `json:"locale"`
	Title         string    `json:"title"`
	Content       string    `json:"content"`
	Excerpt       *string   `json:"excerpt"`
	EditorType    string    `json:"editor_type"`
	EditorID      int64     `json:"editor_id"`
	ChangeNotes   *string   `json:"change_notes"`
	CreatedAt     time.Time `json:"created_at"`
}

func (ArticleVersion) TableName() string { return "kb_article_versions" }

// ArticleFeedback is one "was this helpful?" answer.
type ArticleFeedback struct {
	ID        int64     `json:"id"`
	ArticleID int64     `json:"article_id"`
	UserType  *string   `json:"user_type"`
	UserID    *int64    `json:"user_id"`
	IsHelpful bool      `json:"is_helpful"`
	Comment   *string   `json:"comment"`
	IPAddress *string   `json:"ip_address" db:"ip_address"`
	CreatedAt time.Time `json:"created_at"`
}

func (ArticleFeedback) TableName() string { return "kb_article_feedback" }

// ArticleRelation links an article to a related one, in order.
type ArticleRelation struct {
	ID               int64     `json:"id"`
	ArticleID        int64     `json:"article_id"`
	RelatedArticleID int64     `json:"related_article_id"`
	SortOrder        int       `json:"sort_order"`
	CreatedAt        time.Time `json:"created_at"`
	UpdatedAt        time.Time `json:"updated_at"`
}

func (ArticleRelation) TableName() string { return "kb_article_relations" }

// Collection is a curated, ordered list of articles. Like a category, its Name, Slug and
// Description mirror its default-language version; write it with SaveCollection.
type Collection struct {
	ID          int64      `json:"id"`
	Name        string     `json:"name"`
	Slug        string     `json:"slug"`
	Description *string    `json:"description"`
	IsActive    bool       `json:"is_active" db:",default"`
	SortOrder   int        `json:"sort_order"`
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
	DeletedAt   *time.Time `json:"deleted_at"`
}

func (Collection) TableName() string { return "kb_collections" }

// CollectionTranslation is one language version of a collection.
type CollectionTranslation struct {
	ID           int64     `json:"id"`
	CollectionID int64     `json:"collection_id"`
	Locale       string    `json:"locale"`
	Name         string    `json:"name"`
	Slug         string    `json:"slug"`
	Description  *string   `json:"description"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

func (CollectionTranslation) TableName() string { return "kb_collection_translations" }

// CollectionArticle is an article's place in a collection.
type CollectionArticle struct {
	ID           int64     `json:"id"`
	CollectionID int64     `json:"collection_id"`
	ArticleID    int64     `json:"article_id"`
	SortOrder    int       `json:"sort_order"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

func (CollectionArticle) TableName() string { return "kb_collection_article" }

// ArticleAsset is an image or file an article owns. Locale is nil for shared assets (the default
// language's are shared) or a non-default language.
type ArticleAsset struct {
	ID           int64     `json:"id"`
	UUID         string    `json:"uuid" db:"uuid"`
	ArticleID    int64     `json:"article_id"`
	Kind         AssetKind `json:"kind"`
	Locale       *string   `json:"locale"`
	Disk         string    `json:"disk"`
	Path         string    `json:"path"`
	OriginalName string    `json:"original_name"`
	MimeType     string    `json:"mime_type"`
	Size         int64     `json:"size"`
	Width        *int      `json:"width"`
	Height       *int      `json:"height"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

func (ArticleAsset) TableName() string { return "kb_article_assets" }

// Migrations creates the kb_* tables in their final shape; Register adds them.
var Migrations = []db.Migration{{Name: "2026_12_07_700000_create_knowledge_base_tables", Run: func(ctx context.Context) error {
	tables := []struct {
		name string
		def  func(t *schema.Blueprint)
	}{
		{"kb_categories", func(t *schema.Blueprint) {
			t.ID()
			t.ForeignID("parent_id").Nullable().References("kb_categories").NullOnDelete()
			t.String("name")
			t.String("slug").Unique()
			t.Text("description").Nullable()
			t.String("icon").Nullable()
			t.String("visibility").Length(16).Default("public")
			t.Boolean("is_active").Default(true).Index()
			t.Integer("sort_order").Default(0)
			t.Timestamps()
			t.SoftDeletes()
		}},
		{"kb_category_translations", func(t *schema.Blueprint) {
			t.ID()
			t.ForeignID("category_id").References("kb_categories").CascadeOnDelete()
			translationColumns(t, "name")
			t.Text("description").Nullable()
			t.Timestamps()
			t.Unique("category_id", "locale")
			t.Unique("locale", "slug")
		}},
		{"kb_articles", func(t *schema.Blueprint) {
			t.ID()
			t.String("uuid").Length(36).Unique()
			t.ForeignID("category_id").References("kb_categories").RestrictOnDelete()
			t.String("title")
			t.String("slug").Unique()
			t.LongText("content")
			t.Text("excerpt").Nullable()
			t.Morphs("author")
			t.String("status").Length(16).Default("draft")
			t.String("visibility").Length(16).Default("public")
			seoColumns(t)
			t.BigInteger("view_count").Default(0)
			t.Integer("helpful_count").Default(0)
			t.Integer("not_helpful_count").Default(0)
			t.Timestamp("published_at").Nullable()
			t.Integer("current_version").Default(1)
			t.Integer("sort_order").Default(0)
			t.JSON("metadata").Nullable()
			t.Timestamps()
			t.SoftDeletes()
		}},
		{"kb_article_translations", func(t *schema.Blueprint) {
			t.ID()
			t.ForeignID("article_id").References("kb_articles").CascadeOnDelete()
			translationColumns(t, "title")
			t.LongText("content")
			t.Text("excerpt").Nullable()
			seoColumns(t)
			t.String("status").Length(16).Default("draft")
			t.Timestamp("published_at").Nullable()
			t.Boolean("is_outdated").Default(false).Index()
			t.Timestamp("outdated_at").Nullable()
			t.Timestamps()
			t.Unique("article_id", "locale")
			t.Unique("locale", "slug")
		}},
		{"kb_article_versions", func(t *schema.Blueprint) {
			t.ID()
			t.ForeignID("article_id").References("kb_articles").CascadeOnDelete()
			t.Integer("version_number")
			t.String("locale").Length(16).Nullable()
			t.String("title")
			t.LongText("content")
			t.Text("excerpt").Nullable()
			t.Morphs("editor")
			t.Text("change_notes").Nullable()
			t.Timestamp("created_at")
			t.Unique("article_id", "version_number")
		}},
		{"kb_article_feedback", func(t *schema.Blueprint) {
			t.ID()
			t.ForeignID("article_id").References("kb_articles").CascadeOnDelete()
			t.NullableMorphs("user")
			t.Boolean("is_helpful")
			t.Text("comment").Nullable()
			t.String("ip_address").Length(45).Nullable()
			t.Timestamp("created_at")
		}},
		{"kb_article_relations", func(t *schema.Blueprint) {
			t.ID()
			t.ForeignID("article_id").References("kb_articles").CascadeOnDelete()
			t.ForeignID("related_article_id").References("kb_articles").CascadeOnDelete()
			t.Integer("sort_order").Default(0)
			t.Timestamps()
			t.Unique("article_id", "related_article_id")
		}},
		{"kb_collections", func(t *schema.Blueprint) {
			t.ID()
			t.String("name")
			t.String("slug").Unique()
			t.Text("description").Nullable()
			t.Boolean("is_active").Default(true).Index()
			t.Integer("sort_order").Default(0)
			t.Timestamps()
			t.SoftDeletes()
		}},
		{"kb_collection_translations", func(t *schema.Blueprint) {
			t.ID()
			t.ForeignID("collection_id").References("kb_collections").CascadeOnDelete()
			translationColumns(t, "name")
			t.Text("description").Nullable()
			t.Timestamps()
			t.Unique("collection_id", "locale")
			t.Unique("locale", "slug")
		}},
		{"kb_collection_article", func(t *schema.Blueprint) {
			t.ID()
			t.ForeignID("collection_id").References("kb_collections").CascadeOnDelete()
			t.ForeignID("article_id").References("kb_articles").CascadeOnDelete()
			t.Integer("sort_order").Default(0)
			t.Timestamps()
			t.Unique("collection_id", "article_id")
		}},
		{"kb_article_assets", func(t *schema.Blueprint) {
			t.ID()
			t.String("uuid").Length(36).Unique()
			t.ForeignID("article_id").References("kb_articles").CascadeOnDelete()
			t.String("kind").Length(16)
			t.String("locale").Length(16).Nullable()
			t.String("disk")
			t.String("path")
			t.String("original_name")
			t.String("mime_type")
			t.BigInteger("size")
			t.Integer("width").Nullable()
			t.Integer("height").Nullable()
			t.Timestamps()
			t.Index("article_id", "locale")
		}},
	}
	for _, table := range tables {
		if err := schema.Create(ctx, table.name, table.def); err != nil {
			return err
		}
	}
	return nil
}}}

func translationColumns(t *schema.Blueprint, label string) {
	t.String("locale").Length(16)
	t.String(label)
	t.String("slug")
}

func seoColumns(t *schema.Blueprint) {
	t.String("seo_title").Nullable()
	t.Text("seo_description").Nullable()
	t.String("seo_keywords").Nullable()
}
