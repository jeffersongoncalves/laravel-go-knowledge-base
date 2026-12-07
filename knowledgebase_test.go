package knowledgebase_test

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"maps"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	kb "github.com/jeffersongoncalves/laravel-go-knowledge-base"
)

var author = kb.Ref{Type: "users", ID: 1}

func ok(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func newApp(t *testing.T, env map[string]string) (*laraveltest.Client, context.Context) {
	t.Helper()
	vars := map[string]string{"DATABASE_URL": "sqlite::memory:", "APP_URL": "https://example.com", "KB_LOCALES": "en,de"}
	maps.Copy(vars, env)
	client := laraveltest.New(t, laravel.Options{
		Drivers:  []db.Driver{sqlite.Driver},
		Packages: []laravel.Package{kb.New()},
	}, laraveltest.Env(vars), laraveltest.RefreshDatabase, laraveltest.FakeDisk("local"))
	return client, client.Context()
}

func category(t *testing.T, ctx context.Context, name string, parent *int64, visibility kb.Audience) kb.Category {
	t.Helper()
	c, err := kb.CreateCategory(ctx, kb.Category{Name: name, ParentID: parent, Visibility: visibility})
	ok(t, err)
	return c
}

func article(t *testing.T, ctx context.Context, title, content string, categoryID int64, visibility kb.Audience, publish bool) kb.Article {
	t.Helper()
	a, err := kb.CreateArticle(ctx, kb.Article{Title: title, Content: content, CategoryID: categoryID, Visibility: visibility}, author)
	ok(t, err)
	if publish {
		ok(t, kb.PublishArticle(ctx, &a))
	}
	return a
}

func translate(t *testing.T, ctx context.Context, a kb.Article, locale, title, slug, content string) kb.ArticleTranslation {
	t.Helper()
	tr := kb.ArticleTranslation{ArticleID: a.ID, Locale: locale, Title: title, Slug: slug, Content: content,
		Status: kb.TranslationPublished}
	ok(t, kb.SaveArticleTranslation(ctx, &tr))
	return tr
}

func TestTranslationsMirrorGuardAndHistory(t *testing.T) {
	client, ctx := newApp(t, nil)
	cat := category(t, ctx, "Getting Started", nil, "")
	if cat.Slug != "getting-started" || !cat.IsActive || cat.Visibility != kb.Public {
		t.Fatalf("category = %+v", cat)
	}
	a := article(t, ctx, "Install Guide", "<p>v1</p>", cat.ID, "", false)
	en, found, err := kb.ArticleTranslationFor(ctx, a.ID, "en")
	ok(t, err)
	if a.Slug != "install-guide" || a.Status != kb.Draft || !found || en.Slug != "install-guide" || en.Status != kb.TranslationDraft {
		t.Fatalf("article = %+v, en = %+v", a, en)
	}
	ok(t, kb.PublishArticle(ctx, &a))
	en, _, _ = kb.ArticleTranslationFor(ctx, a.ID, "en")
	if en.Status != kb.TranslationPublished {
		t.Errorf("en status = %s", en.Status)
	}

	de := translate(t, ctx, a, "de", "Installation", "installation", "<p>de</p>")
	other := article(t, ctx, "Other", "x", cat.ID, "", true)
	for name, tr := range map[string]kb.ArticleTranslation{
		"second de":  {ArticleID: a.ID, Locale: "de", Title: "x", Slug: "x-de", Content: "x"},
		"unknown fr": {ArticleID: a.ID, Locale: "fr", Title: "x", Slug: "x-fr", Content: "x"},
		"taken slug": {ArticleID: other.ID, Locale: "de", Title: "x", Slug: "installation", Content: "x"},
	} {
		if err := kb.SaveArticleTranslation(ctx, &tr); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
	other.Slug = "installation"
	if err := kb.SaveArticle(ctx, &other); err == nil {
		t.Error("article slug taken by another article's version")
	}

	a.Content = "<p>v2</p>"
	ok(t, kb.UpdateArticle(ctx, &a, author, "content", true))
	de, _, _ = kb.ArticleTranslationFor(ctx, a.ID, "de")
	if a.CurrentVersion != 2 || !de.IsOutdated || de.OutdatedAt == nil {
		t.Errorf("version %d, de outdated %v", a.CurrentVersion, de.IsOutdated)
	}
	outdated, err := kb.OutdatedTranslations(ctx, "de")
	ok(t, err)
	if len(outdated) != 1 {
		t.Errorf("outdated = %d", len(outdated))
	}
	de.Content = "<p>de v2</p>"
	ok(t, kb.UpdateArticleTranslation(ctx, &a, &de, author, ""))
	if de.IsOutdated || a.CurrentVersion != 3 {
		t.Errorf("de outdated %v, version %d", de.IsOutdated, a.CurrentVersion)
	}
	versions, err := kb.ArticleVersions(ctx, a.ID)
	ok(t, err)
	if len(versions) != 3 || *versions[0].ChangeNotes != "Initial version" || *versions[2].Locale != "de" {
		t.Errorf("versions = %+v", versions)
	}

	// Editing the default-language version writes the article row.
	en, _, _ = kb.ArticleTranslationFor(ctx, a.ID, "en")
	en.Title = "Install guide v2"
	ok(t, kb.SaveArticleTranslation(ctx, &en))
	ok(t, model.Refresh(ctx, &a))
	if a.Title != "Install guide v2" {
		t.Errorf("mirrored title = %q", a.Title)
	}
	if err := kb.DeleteArticleTranslation(ctx, en); !errors.Is(err, kb.ErrAuthoritative) {
		t.Errorf("delete authoritative = %v", err)
	}

	client.Command("kb:verify-translations").AssertSuccessful()
	_, err = model.Query[kb.Article]().WhereEq("id", a.ID).Update(ctx, db.Values{"title": "drifted"})
	ok(t, err)
	drift, err := kb.Drift(ctx)
	ok(t, err)
	if !reflect.DeepEqual(drift, []string{"Article #1 [en] differs in [title]."}) {
		t.Errorf("drift = %v", drift)
	}
	client.Command("kb:verify-translations").AssertFailed()

	f, err := kb.AddFeedback(ctx, &a, true, nil, "great", "127.0.0.1")
	ok(t, err)
	if a.HelpfulCount != 1 || f.UserID != nil {
		t.Errorf("helpful = %d", a.HelpfulCount)
	}
}

func TestHelpCenter(t *testing.T) {
	_, ctx := newApp(t, nil)
	guides := category(t, ctx, "Guides", nil, "")
	ok(t, kb.SaveCategoryTranslation(ctx, &kb.CategoryTranslation{CategoryID: guides.ID, Locale: "de", Name: "Anleitungen", Slug: "anleitungen"}))
	staff := category(t, ctx, "Staff Tools", &guides.ID, kb.Internal)
	old := category(t, ctx, "Old", nil, "")
	old.IsActive = false
	ok(t, kb.SaveCategory(ctx, &old))

	first := article(t, ctx, "First", "<p>first</p>", guides.ID, "", true)
	translate(t, ctx, first, "de", "Erste", "erste", "<p>erste</p>")
	customers := article(t, ctx, "For Customers", "c", guides.ID, kb.Customers, true)
	internal := article(t, ctx, "Staff Only", "s", staff.ID, "", true)
	draft := article(t, ctx, "Draft", "d", guides.ID, "", false)
	inactive := article(t, ctx, "Old One", "o", old.ID, "", true)
	for i, id := range []int64{internal.ID, customers.ID} {
		ok(t, model.Create(ctx, &kb.ArticleRelation{ArticleID: first.ID, RelatedArticleID: id, SortOrder: i}))
	}

	roots, err := kb.HelpCategories(ctx, "en", kb.Public)
	ok(t, err)
	if len(roots) != 1 || roots[0].Name != "Guides" || roots[0].ArticlesCount != 1 || len(roots[0].Children) != 0 {
		t.Fatalf("public tree = %+v", roots)
	}
	roots, err = kb.HelpCategories(ctx, "de", kb.Internal)
	ok(t, err)
	if len(roots) != 1 || roots[0].Name != "Anleitungen" || roots[0].ArticlesCount != 2 ||
		len(roots[0].Children) != 1 || roots[0].Children[0].ArticlesCount != 1 || roots[0].Children[0].Locale != "en" {
		t.Fatalf("staff tree = %+v", roots)
	}

	page, err := kb.HelpArticle(ctx, "first", "de", kb.Public)
	ok(t, err)
	if page == nil || page.Locale != "de" || page.Slug != "erste" || page.RedirectSlug != "erste" || page.IsFallback ||
		!reflect.DeepEqual(page.Alternates, map[string]string{"en": "first", "de": "erste"}) ||
		len(page.Breadcrumb) != 1 || page.Breadcrumb[0].Translation.Name != "Anleitungen" || len(page.Related) != 0 {
		t.Fatalf("page = %+v", page)
	}
	page, err = kb.HelpArticle(ctx, "erste", "de", kb.Customers)
	ok(t, err)
	if page.RedirectSlug != "" || len(page.Related) != 1 || page.Related[0].Model.ID != customers.ID || page.Related[0].Locale != "en" {
		t.Errorf("customer related = %+v", page.Related)
	}
	page, err = kb.HelpArticle(ctx, "for-customers", "de", kb.Customers)
	ok(t, err)
	if page == nil || !page.IsFallback || page.Locale != "en" {
		t.Errorf("fallback page = %+v", page)
	}
	for _, c := range []struct {
		slug     string
		audience kb.Audience
	}{{"for-customers", kb.Public}, {"staff-only", kb.Customers}, {draft.Slug, kb.Internal}, {inactive.Slug, kb.Internal}, {"nope", kb.Internal}} {
		if page, err := kb.HelpArticle(ctx, c.slug, "en", c.audience); err != nil || page != nil {
			t.Errorf("%s for %s = %+v, %v", c.slug, c.audience, page, err)
		}
	}
	page, err = kb.HelpArticle(ctx, "staff-only", "en", kb.Internal)
	ok(t, err)
	if page == nil || len(page.Breadcrumb) != 2 || page.Breadcrumb[0].Model.ID != guides.ID {
		t.Errorf("staff breadcrumb = %+v", page)
	}

	cp, err := kb.HelpCategory(ctx, "guides", "de", kb.Public)
	ok(t, err)
	if cp == nil || cp.RedirectSlug != "anleitungen" || len(cp.Articles) != 1 || cp.Articles[0].Slug != "erste" {
		t.Errorf("category page = %+v", cp)
	}
	if cp, _ := kb.HelpCategory(ctx, "staff-tools", "en", kb.Public); cp != nil {
		t.Error("internal category served to the public")
	}

	ok(t, kb.DeleteCategory(ctx, &guides))
	roots, err = kb.HelpCategories(ctx, "en", kb.Internal)
	ok(t, err)
	if len(roots) != 0 {
		t.Errorf("deleted category subtree still visible: %+v", roots)
	}
}

func TestMissingTranslationHide(t *testing.T) {
	_, ctx := newApp(t, map[string]string{"KB_MISSING_TRANSLATION": "hide"})
	guides := category(t, ctx, "Guides", nil, "")
	translated := article(t, ctx, "Translated", "t", guides.ID, "", true)
	translate(t, ctx, translated, "de", "Übersetzt", "uebersetzt", "t")
	article(t, ctx, "English Only", "e", guides.ID, "", true)

	if page, err := kb.HelpArticle(ctx, "english-only", "de", kb.Public); err != nil || page != nil {
		t.Errorf("hidden page = %+v, %v", page, err)
	}
	roots, err := kb.HelpCategories(ctx, "de", kb.Public)
	ok(t, err)
	if len(roots) != 0 {
		t.Errorf("category without a de version shown under hide: %+v", roots)
	}
	roots, err = kb.HelpCategories(ctx, "en", kb.Public)
	ok(t, err)
	if len(roots) != 1 || roots[0].ArticlesCount != 2 {
		t.Errorf("en tree = %+v", roots)
	}
}

func TestInvalidLocaleConfigStopsStartup(t *testing.T) {
	if err := (kb.Config{Locales: []string{"en"}, DefaultLocale: "de", MissingTranslation: kb.MissingFallback}).Validate(); err == nil {
		t.Error("default outside locales")
	}
	if err := (kb.Config{Locales: []string{"en"}, DefaultLocale: "en", MissingTranslation: "nope"}).Validate(); err == nil {
		t.Error("unknown missing translation")
	}
}

func TestSearch(t *testing.T) {
	_, ctx := newApp(t, nil)
	guides := category(t, ctx, "Guides", nil, "")
	install := article(t, ctx, "Install", "Works 100% of the time", guides.ID, "", true)
	translate(t, ctx, install, "de", "Installation", "installation", "Funktioniert immer")
	english := article(t, ctx, "Upgrade", "Also 100% reliable", guides.ID, "", true)
	article(t, ctx, "Secret", "100% internal", guides.ID, kb.Internal, true)

	titles := func(results []kb.SearchResult, err error) []string {
		t.Helper()
		ok(t, err)
		var out []string
		for _, r := range results {
			title := r.Article.Title
			if r.Served != nil {
				title = r.ServedLocale + ":" + r.Served.Title
			}
			out = append(out, title)
		}
		return out
	}
	if got := titles(kb.Search(ctx, "100%", kb.SearchOptions{})); len(got) != 2 {
		t.Errorf("public 100%% = %v", got)
	}
	if got := titles(kb.Search(ctx, "100_", kb.SearchOptions{})); len(got) != 0 {
		t.Errorf("_ must be literal: %v", got)
	}
	if got := titles(kb.Search(ctx, "100%", kb.SearchOptions{IncludeInternal: true})); len(got) != 3 {
		t.Errorf("include internal = %v", got)
	}
	if got := titles(kb.Search(ctx, "100%", kb.SearchOptions{Visibility: kb.Internal})); !reflect.DeepEqual(got, []string{"Secret"}) {
		t.Errorf("staff only = %v", got)
	}
	if got := titles(kb.HelpSearch(ctx, "funktioniert", "de", 0, kb.Public)); !reflect.DeepEqual(got, []string{"de:Installation"}) {
		t.Errorf("de = %v", got)
	}
	// "Install" has a de version that doesn't match, so only "Upgrade" falls back to en.
	if got := titles(kb.HelpSearch(ctx, "100%", "de", 0, kb.Public)); !reflect.DeepEqual(got, []string{"en:" + english.Title}) {
		t.Errorf("de fallback = %v", got)
	}
}

func pngBytes(t *testing.T) []byte {
	var b bytes.Buffer
	ok(t, png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 2, 3))))
	return b.Bytes()
}

func TestAssets(t *testing.T) {
	client, ctx := newApp(t, nil)
	guides := category(t, ctx, "Guides", nil, "")
	a := article(t, ctx, "With Assets", "x", guides.ID, "", true)
	translate(t, ctx, a, "de", "Mit Dateien", "mit-dateien", "x")

	logo, err := kb.StoreAsset(ctx, a, "My Logo.png", pngBytes(t), kb.Image, "en")
	ok(t, err)
	if logo.Locale != nil || !strings.HasPrefix(logo.Path, "knowledge-base/articles/"+a.UUID+"/shared/my-logo-") ||
		!strings.HasSuffix(logo.Path, ".png") || *logo.Width != 2 || *logo.Height != 3 || logo.MimeType != "image/png" {
		t.Fatalf("logo = %+v", logo)
	}
	client.Disk("local").AssertExists(logo.Path)
	doc, err := kb.StoreAsset(ctx, a, "manual.pdf", []byte("%PDF-1.4\n%test\n"), kb.File, "de")
	ok(t, err)
	if *doc.Locale != "de" || !strings.Contains(doc.Path, "/de/manual-") {
		t.Fatalf("doc = %+v", doc)
	}
	if _, err := kb.StoreAsset(ctx, a, "evil.png", []byte("<script>alert(1)</script>"), kb.Image, ""); err == nil {
		t.Error("text accepted as an image")
	}
	if _, err := kb.StoreAsset(ctx, a, "x.pdf", []byte("%PDF-1.4\n"), kb.File, "fr"); err == nil {
		t.Error("unconfigured locale accepted")
	}

	content := `<p>See <img data-id="` + logo.UUID + `" src="old.png"> <img data-id="gone-image">` +
		`<a href="/storage/` + doc.Path + `?download=1">manual</a> ` +
		`<a href="https://cdn.test/knowledge-base/articles/` + a.UUID + `/shared/removed.pdf">removed <b>file</b></a> ` +
		`<a href="https://laravel.com">laravel</a></p>`
	out, err := kb.ResolveAssets(ctx, content, a, true)
	ok(t, err)
	logoURL := "https://example.com/knowledge-base/assets/" + logo.UUID + "/" + strings.TrimPrefix(logo.Path, "knowledge-base/articles/"+a.UUID+"/shared/")
	want := `<p>See <img data-id="` + logo.UUID + `" src="` + logoURL + `"/> ` +
		`<a href="https://example.com/knowledge-base/assets/` + doc.UUID + `/` + doc.Path[strings.LastIndex(doc.Path, "/")+1:] + `">manual</a> ` +
		`removed <b>file</b> <a href="https://laravel.com">laravel</a></p>`
	if out != want {
		t.Errorf("resolved:\n got %s\nwant %s", out, want)
	}
	if same, _ := kb.ResolveAssets(ctx, "<p>plain</p>", a, true); same != "<p>plain</p>" {
		t.Errorf("plain content changed: %s", same)
	}
	a.Content = content
	ok(t, kb.SaveArticle(ctx, &a))
	broken, err := kb.BrokenReferences(ctx, a)
	ok(t, err)
	if !reflect.DeepEqual(broken, map[string][]string{"en": {"gone-image", "shared/removed.pdf"}}) {
		t.Errorf("broken = %v", broken)
	}
	usage, err := kb.AssetUsage(ctx, doc)
	ok(t, err)
	if !reflect.DeepEqual(usage, []string{"en"}) {
		t.Errorf("usage = %v", usage)
	}

	client.Get(strings.TrimPrefix(logoURL, "https://example.com")).AssertOK().
		AssertHeader("Content-Type", "image/png").AssertHeader("Cache-Control", "public, max-age=3600").
		AssertHeader("X-Content-Type-Options", "nosniff")

	a.Visibility = kb.Internal
	ok(t, kb.SaveArticle(ctx, &a))
	client.Get(strings.TrimPrefix(logoURL, "https://example.com")).AssertNotFound()
	signed, err := kb.AssetURL(ctx, logo, nil)
	ok(t, err)
	if !strings.Contains(signed, "signature=") {
		t.Fatalf("signed = %s", signed)
	}
	client.Do(httptest.NewRequest("GET", signed, nil)).AssertOK().AssertHeader("Cache-Control", "private, no-store")
	client.Do(httptest.NewRequest("GET", strings.Replace(signed, "signature=", "signature=x", 1), nil)).AssertNotFound()

	de, _, _ := kb.ArticleTranslationFor(ctx, a.ID, "de")
	ok(t, kb.DeleteArticleTranslation(ctx, de))
	client.Disk("local").AssertMissing(doc.Path).AssertExists(logo.Path)
	ok(t, kb.ForceDeleteArticle(ctx, a))
	client.Disk("local").AssertMissing(logo.Path)
	if n, _ := model.Query[kb.ArticleAsset]().Count(ctx); n != 0 {
		t.Errorf("assets left = %d", n)
	}
}

func TestCollections(t *testing.T) {
	_, ctx := newApp(t, nil)
	guides := category(t, ctx, "Guides", nil, "")
	one := article(t, ctx, "One", "1", guides.ID, "", true)
	two := article(t, ctx, "Two", "2", guides.ID, "", true)
	secret := article(t, ctx, "Secret", "s", guides.ID, kb.Customers, true)
	c, err := kb.CreateCollection(ctx, kb.Collection{Name: "Onboarding"})
	ok(t, err)
	for _, id := range []int64{one.ID, secret.ID, two.ID} {
		ok(t, kb.AddToCollection(ctx, c.ID, id, nil))
	}
	if err := kb.AddToCollection(ctx, c.ID, one.ID, nil); err == nil {
		t.Error("article added twice")
	}
	ok(t, kb.ReorderCollection(ctx, c.ID, []int64{two.ID, secret.ID, one.ID}))
	ok(t, kb.SaveCollectionTranslation(ctx, &kb.CollectionTranslation{CollectionID: c.ID, Locale: "de", Name: "Einstieg", Slug: "einstieg"}))

	page, err := kb.HelpCollection(ctx, "onboarding", "de", kb.Public)
	ok(t, err)
	if page == nil || page.Translation.Name != "Einstieg" || page.RedirectSlug != "einstieg" || len(page.Articles) != 2 ||
		page.Articles[0].Model.ID != two.ID || page.Articles[1].Model.ID != one.ID {
		t.Fatalf("collection page = %+v", page)
	}
	page, err = kb.HelpCollection(ctx, "einstieg", "en", kb.Customers)
	ok(t, err)
	if len(page.Articles) != 3 {
		t.Errorf("customer articles = %d", len(page.Articles))
	}
	c.IsActive = false
	ok(t, kb.SaveCollection(ctx, &c))
	if page, _ := kb.HelpCollection(ctx, "onboarding", "en", kb.Public); page != nil {
		t.Error("inactive collection served")
	}
}
