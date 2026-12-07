package knowledgebase

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"image"
	_ "image/gif"  // image sizes
	_ "image/jpeg" // image sizes
	_ "image/png"  // image sizes
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/gabriel-vasile/mimetype"
	"go.laravel.com/model"
	"go.laravel.com/storage"
	"go.laravel.com/str"
	"go.laravel.com/urls"
	"go.laravel.com/web"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// Every article keeps its images and files in {Directory}/articles/{article uuid}/{shared|locale}
// on the disk they were stored on. Content refers to an asset by its uuid (an image's data-id, a
// link's data-kb-asset) or its path; ResolveAssets turns those references into current URLs.

var extensions = map[string]string{"image/jpeg": "jpg", "image/png": "png", "image/webp": "webp",
	"image/avif": "avif", "image/gif": "gif", "image/svg+xml": "svg", "application/pdf": "pdf"}

// StoreAsset stores an image or file for an article. An empty locale (or the default one) stores a
// shared asset; an unconfigured locale is rejected, and so is a type or size the config doesn't
// accept for the kind (the type is detected from the contents, not the name).
func StoreAsset(ctx context.Context, a Article, name string, content []byte, kind AssetKind, locale string) (ArticleAsset, error) {
	cfg := cfgOf(ctx)
	var scope *string
	if locale != "" {
		if !IsConfigured(ctx, locale) {
			return ArticleAsset{}, fmt.Errorf("knowledgebase: locale [%s] is not configured", locale)
		}
		if locale != cfg.DefaultLocale {
			scope = &locale
		}
	}
	mime, _, _ := strings.Cut(mimetype.Detect(content).String(), ";")
	accepted, maxKB := cfg.FileTypes, cfg.FileMaxSize
	if kind == Image {
		accepted, maxKB = cfg.ImageTypes, cfg.ImageMaxSize
	}
	if len(content) == 0 || maxKB > 0 && len(content) > maxKB*1024 {
		return ArticleAsset{}, web.Errorf(http.StatusUnprocessableEntity, "The file may not be empty or larger than %d kilobytes.", maxKB)
	}
	if len(accepted) > 0 && !slices.Contains(accepted, mime) {
		return ArticleAsset{}, web.Errorf(http.StatusUnprocessableEntity, "The file must be of type: %s.", strings.Join(accepted, ", "))
	}
	scopeDir := "shared"
	if scope != nil {
		scopeDir = *scope
	}
	asset := ArticleAsset{ArticleID: a.ID, UUID: str.UUID(), Kind: kind, Locale: scope, Disk: cfg.Disk,
		Path:         articleDirectory(ctx, a) + "/" + scopeDir + "/" + fileName(name, mime),
		OriginalName: path.Base(strings.ReplaceAll(name, `\`, "/")), MimeType: mime, Size: int64(len(content))}
	if kind == Image {
		if c, _, err := image.DecodeConfig(bytes.NewReader(content)); err == nil {
			asset.Width, asset.Height = &c.Width, &c.Height
		}
	}
	if err := storage.Use(cfg.Disk).Put(ctx, asset.Path, content); err != nil {
		return ArticleAsset{}, err
	}
	return asset, model.Create(ctx, &asset)
}

// fileName is a readable name from the original, a short random code and the type's extension.
func fileName(original, mime string) string {
	base := path.Base(strings.ReplaceAll(original, `\`, "/"))
	base = str.Take(str.Slug(strings.TrimSuffix(base, path.Ext(base))), 60)
	if base == "" {
		base = "file"
	}
	ext := extensions[mime]
	if ext == "" {
		ext = "bin"
	}
	code := make([]byte, 3)
	rand.Read(code)
	return base + "-" + hex.EncodeToString(code) + "." + ext
}

func articleDirectory(ctx context.Context, a Article) string {
	return strings.Trim(cfgOf(ctx).Directory, "/") + "/articles/" + a.UUID
}

// AssetURL is an asset's current URL: through the asset route, plain when its article is publicly
// visible and temporarily signed otherwise; the disk's own URL when the route is off. public
// skips looking up the article's visibility when the caller already knows it.
func AssetURL(ctx context.Context, asset ArticleAsset, public *bool) (string, error) {
	cfg := cfgOf(ctx)
	if !cfg.Route {
		return storage.Use(asset.Disk).URL(ctx, asset.Path)
	}
	if public == nil {
		visible, err := AssetServedPublicly(ctx, asset)
		if err != nil {
			return "", err
		}
		public = &visible
	}
	params := []any{"asset", asset.UUID, "name", path.Base(asset.Path)}
	if *public {
		return urls.Route(ctx, AssetRoute, params...)
	}
	// Rounded up to the end of the hour, so the URL stays the same for a while and browsers reuse it.
	expires := now(ctx).Add(time.Duration(max(1, cfg.SignedURLMinutes)) * time.Minute).Truncate(time.Hour).
		Add(time.Hour - time.Second)
	return urls.TemporarySignedRouteUntil(ctx, AssetRoute, expires, params...)
}

// AssetServedPublicly reports whether anyone may open an asset: its article exists, isn't deleted
// and is publicly visible.
func AssetServedPublicly(ctx context.Context, asset ArticleAsset) (bool, error) {
	a, err := Articles().WhereEq("id", asset.ArticleID).First(ctx)
	if err != nil {
		return false, ignoreNotFound(err)
	}
	return ArticleVisibleTo(ctx, a, Public)
}

// ServeAsset is GET /{RoutePrefix}/{asset}/{name?}: the asset of a publicly visible article for
// anyone, any other only with a valid signature; everything else is a 404.
func (p *Package) ServeAsset(r *web.Request) *web.Response {
	asset, err := model.Query[ArticleAsset]().WhereEq("uuid", strings.ToLower(r.PathValue("asset"))).First(r)
	if err != nil {
		if err = ignoreNotFound(err); err != nil {
			return web.Fail(err)
		}
		return web.Abort(http.StatusNotFound)
	}
	public, err := AssetServedPublicly(r, asset)
	if err != nil {
		return web.Fail(err)
	}
	if !public && !r.HasValidSignature() {
		return web.Abort(http.StatusNotFound)
	}
	disk := storage.Use(asset.Disk)
	if exists, err := disk.Exists(r, asset.Path); err != nil || !exists {
		return web.Abort(http.StatusNotFound)
	}
	res := web.DiskFile(disk, asset.Path)
	res.Header.Set("Content-Type", asset.MimeType)
	res.Header.Set("X-Content-Type-Options", "nosniff")
	res.Header.Set("Cache-Control", "private, no-store")
	if public {
		res.Header.Set("Cache-Control", fmt.Sprintf("public, max-age=%d", max(0, p.config.CacheMaxAge)))
	}
	// SVG can carry scripts: never run them when the file is opened directly.
	if asset.MimeType == "image/svg+xml" {
		res.Header.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	}
	return res
}

// ArticleAssets is an article's assets.
func ArticleAssets(ctx context.Context, articleID int64) ([]ArticleAsset, error) {
	return model.Query[ArticleAsset]().WhereEq("article_id", articleID).OrderBy("id").Get(ctx)
}

// DeleteAsset removes an asset's row and file. Deleting an asset still in use is allowed: show
// AssetUsage first.
func DeleteAsset(ctx context.Context, asset ArticleAsset) error {
	if err := model.Delete(ctx, &asset); err != nil {
		return err
	}
	return storage.Use(asset.Disk).Delete(ctx, asset.Path)
}

// DeleteAssetsForLocale removes every asset scoped to one language of an article.
func DeleteAssetsForLocale(ctx context.Context, articleID int64, locale string) error {
	assets, err := ArticleAssets(ctx, articleID)
	if err != nil {
		return err
	}
	for _, asset := range assets {
		if deref(asset.Locale) == locale {
			if err := DeleteAsset(ctx, asset); err != nil {
				return err
			}
		}
	}
	return nil
}

// PurgeAssets removes every asset of an article and its folder on every disk they were on.
func PurgeAssets(ctx context.Context, a Article) error {
	assets, err := ArticleAssets(ctx, a.ID)
	if err != nil {
		return err
	}
	disks := []string{cfgOf(ctx).Disk}
	for _, asset := range assets {
		if !slices.Contains(disks, asset.Disk) {
			disks = append(disks, asset.Disk)
		}
		if err := DeleteAsset(ctx, asset); err != nil {
			return err
		}
	}
	for _, disk := range disks {
		if err := storage.Use(disk).DeleteDirectory(ctx, articleDirectory(ctx, a)); err != nil {
			return err
		}
	}
	return nil
}

// ResolveAssets turns article content into displayable HTML: every image whose data-id names an
// asset of the article and every link to one (data-kb-asset, the asset's path, its served URL or
// the article's folder) points at the asset's current URL. forPublic drops images and unlinks
// links whose asset no longer exists. Content without img or a tags is returned unchanged.
func ResolveAssets(ctx context.Context, content string, a Article, forPublic bool) (string, error) {
	if content == "" || !strings.Contains(content, "<img") && !strings.Contains(content, "<a") {
		return content, nil
	}
	assets, err := ArticleAssets(ctx, a.ID)
	if err != nil {
		return "", err
	}
	public := false
	if cfgOf(ctx).Route {
		if public, err = ArticleVisibleTo(ctx, a, Public); err != nil {
			return "", err
		}
	}
	var failed error
	link := func(asset ArticleAsset) string {
		u, err := AssetURL(ctx, asset, &public)
		if err != nil {
			failed = err
		}
		return u
	}
	out := transform(content, func(root *html.Node) {
		for _, img := range elements(root, atom.Img) {
			id := strings.TrimSpace(attr(img, "data-id"))
			if id == "" {
				continue // content from before assets
			}
			if asset := byUUID(assets, id); asset != nil {
				setAttr(img, "src", link(*asset))
			} else if forPublic {
				img.Parent.RemoveChild(img)
			}
		}
		for _, anchor := range elements(root, atom.A) {
			asset, _, ok := linkReference(ctx, anchor, assets, a)
			if !ok {
				continue // an ordinary link
			}
			if asset != nil {
				setAttr(anchor, "href", link(*asset))
			} else if forPublic {
				unlink(anchor)
			}
		}
	})
	return out, failed
}

// AssetUsage is the languages of its article whose current content uses an asset.
func AssetUsage(ctx context.Context, asset ArticleAsset) ([]string, error) {
	a, err := model.Find[Article](ctx, asset.ArticleID)
	if err != nil {
		return nil, ignoreNotFound(err)
	}
	versions, assets, err := scanInputs(ctx, a)
	if err != nil {
		return nil, err
	}
	var used []string
	for _, v := range versions {
		if inUse, _ := scan(ctx, v.content, assets, a); slices.Contains(inUse, asset.UUID) {
			used = append(used, v.locale)
		}
	}
	return used, nil
}

// BrokenReferences is, per language, the references in an article's current content that point
// at no asset of the article.
func BrokenReferences(ctx context.Context, a Article) (map[string][]string, error) {
	versions, assets, err := scanInputs(ctx, a)
	if err != nil {
		return nil, err
	}
	broken := map[string][]string{}
	for _, v := range versions {
		if _, missing := scan(ctx, v.content, assets, a); len(missing) > 0 {
			broken[v.locale] = missing
		}
	}
	return broken, nil
}

type version struct{ locale, content string }

// scanInputs is the current content of every language (the row carries the default one) and the
// article's assets.
func scanInputs(ctx context.Context, a Article) ([]version, []ArticleAsset, error) {
	versions := []version{{DefaultLocale(ctx), a.Content}}
	translations, err := model.Query[ArticleTranslation]().WhereEq("article_id", a.ID).OrderBy("id").Get(ctx)
	if err != nil {
		return nil, nil, err
	}
	for _, t := range translations {
		if i := slices.IndexFunc(versions, func(v version) bool { return v.locale == t.Locale }); i >= 0 {
			versions[i].content = t.Content
		} else {
			versions = append(versions, version{t.Locale, t.Content})
		}
	}
	assets, err := ArticleAssets(ctx, a.ID)
	return versions, assets, err
}

// scan is the asset uuids a piece of content uses and the references that resolve to nothing.
func scan(ctx context.Context, content string, assets []ArticleAsset, a Article) (used, missing []string) {
	if content == "" {
		return nil, nil
	}
	add := func(list *[]string, s string) {
		if !slices.Contains(*list, s) {
			*list = append(*list, s)
		}
	}
	transform(content, func(root *html.Node) {
		for _, img := range elements(root, atom.Img) {
			if id := strings.TrimSpace(attr(img, "data-id")); id != "" {
				if asset := byUUID(assets, id); asset != nil {
					add(&used, asset.UUID)
				} else {
					add(&missing, id)
				}
			}
		}
		for _, anchor := range elements(root, atom.A) {
			if asset, identifier, ok := linkReference(ctx, anchor, assets, a); ok {
				if asset != nil {
					add(&used, asset.UUID)
				} else {
					add(&missing, identifier)
				}
			}
		}
	})
	return used, missing
}

func byUUID(assets []ArticleAsset, id string) *ArticleAsset {
	for i := range assets {
		if assets[i].UUID == id {
			return &assets[i]
		}
	}
	return nil
}

var uuidPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// linkReference is the asset a link points at (nil when it is gone) and the identifier used; ok
// is false for an ordinary link.
func linkReference(ctx context.Context, anchor *html.Node, assets []ArticleAsset, a Article) (*ArticleAsset, string, bool) {
	if id := strings.TrimSpace(attr(anchor, "data-kb-asset")); id != "" {
		return byUUID(assets, id), id, true
	}
	href := attr(anchor, "href")
	if href == "" {
		return nil, "", false
	}
	if i := strings.IndexAny(href, "?#"); i >= 0 {
		href = href[:i]
	}
	if decoded, err := url.QueryUnescape(href); err == nil {
		href = decoded
	}
	// A known asset path anywhere in the URL: robust to a changed site address or disk prefix.
	for i := range assets {
		if assets[i].Path != "" && strings.Contains(href, assets[i].Path) {
			return &assets[i], assets[i].Path, true
		}
	}
	// A served URL names the asset by its uuid.
	if prefix := strings.Trim(cfgOf(ctx).RoutePrefix, "/"); prefix != "" {
		served := regexp.MustCompile(`/` + regexp.QuoteMeta(prefix) + `/([0-9a-fA-F-]{36})(?:/|$)`).FindStringSubmatch(href)
		if served != nil && uuidPattern.MatchString(served[1]) {
			id := strings.ToLower(served[1])
			return byUUID(assets, id), id, true
		}
	}
	for i := range assets {
		if assets[i].UUID != "" && strings.Contains(href, "/"+assets[i].UUID+"/") {
			return &assets[i], assets[i].UUID, true
		}
	}
	// The article's folder: a link to a deleted file is still reported and unlinked for readers.
	if _, rest, found := strings.Cut(href, "/articles/"+a.UUID+"/"); found {
		return nil, rest, true
	}
	return nil, "", false
}

// transform parses content as the children of a div, runs fn and renders the children back.
func transform(content string, fn func(root *html.Node)) string {
	root := &html.Node{Type: html.ElementNode, Data: "div", DataAtom: atom.Div}
	nodes, err := html.ParseFragment(strings.NewReader(content), root)
	if err != nil {
		return content
	}
	for _, n := range nodes {
		root.AppendChild(n)
	}
	fn(root)
	var b strings.Builder
	for c := root.FirstChild; c != nil; c = c.NextSibling {
		html.Render(&b, c)
	}
	return b.String()
}

// elements collects the elements with a tag first, so callers may change the tree.
func elements(root *html.Node, tag atom.Atom) []*html.Node {
	var found []*html.Node
	for n := range root.Descendants() {
		if n.Type == html.ElementNode && n.DataAtom == tag {
			found = append(found, n)
		}
	}
	return found
}

func attr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

func setAttr(n *html.Node, key, val string) {
	for i := range n.Attr {
		if n.Attr[i].Key == key {
			n.Attr[i].Val = val
			return
		}
	}
	n.Attr = append(n.Attr, html.Attribute{Key: key, Val: val})
}

// unlink replaces a link with its children.
func unlink(n *html.Node) {
	for c := n.FirstChild; c != nil; c = n.FirstChild {
		n.RemoveChild(c)
		n.Parent.InsertBefore(c, n)
	}
	n.Parent.RemoveChild(n)
}
