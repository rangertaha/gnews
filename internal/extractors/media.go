// SPDX-License-Identifier: MIT

package extractors

import (
	"strconv"
	"strings"

	"github.com/PuerkitoBio/goquery"

	"github.com/rangertaha/newspaper/internal/urls"
)

// Media holds discovered media URLs (resolved to absolute form).
type Media struct {
	TopImage string
	Images   []string
	Movies   []string
}

// ExtractMedia finds the lead image and other media. body is the extracted
// article subtree (may be nil) and is preferred when falling back to the largest
// in-article image. See docs/metadata.md.
func ExtractMedia(doc *goquery.Document, body *goquery.Selection, pageURL string) Media {
	m := Media{}

	// Top image: og:image → twitter:image → schema image → largest in body.
	if v := firstMeta(doc, "og:image", "og:image:url", "twitter:image", "twitter:image:src"); v != "" {
		m.TopImage = urls.Resolve(pageURL, v)
	} else if v := attrOf(doc, `[itemprop="image"]`, "content"); v != "" {
		m.TopImage = urls.Resolve(pageURL, v)
	} else if img := largestImage(body, pageURL); img != "" {
		m.TopImage = img
	} else {
		// The body cleaner drops <figure>s, so the lead image is often not
		// in body any more: take the largest clearly sized, non-decorative
		// image on the page (newspaper4k's minimum is 300x200).
		m.TopImage = largestSizedImage(doc.Selection, pageURL, 300, 200)
	}

	m.Images = collectImages(doc, pageURL)
	m.Movies = collectMovies(doc, pageURL)
	return m
}

// largestImage returns the absolute URL of the biggest <img> in scope, judged by
// declared width*height (falling back to any image when sizes are absent).
func largestImage(scope *goquery.Selection, pageURL string) string {
	if scope == nil {
		return ""
	}
	var best string
	bestArea := -1
	scope.Find("img").Each(func(_ int, s *goquery.Selection) {
		src := imageSrc(s)
		if src == "" {
			return
		}
		area := dimAttr(s, "width") * dimAttr(s, "height")
		if area > bestArea {
			bestArea = area
			best = src
		}
	})
	if best == "" {
		return ""
	}
	return urls.Resolve(pageURL, best)
}

// collectImages returns all distinct absolute image URLs on the page.
func collectImages(doc *goquery.Document, pageURL string) []string {
	seen := map[string]struct{}{}
	var out []string
	doc.Find("img").Each(func(_ int, s *goquery.Selection) {
		src := imageSrc(s)
		if src == "" {
			return
		}
		abs := urls.Resolve(pageURL, src)
		if _, dup := seen[abs]; !dup {
			seen[abs] = struct{}{}
			out = append(out, abs)
		}
	})
	return out
}

// collectMovies returns embedded video URLs from <video>/<source> and common
// iframe embeds (YouTube/Vimeo).
func collectMovies(doc *goquery.Document, pageURL string) []string {
	seen := map[string]struct{}{}
	var out []string
	add := func(raw string) {
		if raw == "" {
			return
		}
		abs := urls.Resolve(pageURL, raw)
		if _, dup := seen[abs]; !dup {
			seen[abs] = struct{}{}
			out = append(out, abs)
		}
	}
	doc.Find("video source, video").Each(func(_ int, s *goquery.Selection) {
		if src, ok := s.Attr("src"); ok {
			add(src)
		}
	})
	doc.Find("iframe").Each(func(_ int, s *goquery.Selection) {
		if src, ok := s.Attr("src"); ok && isVideoEmbed(src) {
			add(src)
		}
	})
	return out
}

// imageSrc returns the best source attribute for an <img>, preferring src and
// falling back to common lazy-load attributes.
func imageSrc(s *goquery.Selection) string {
	for _, attr := range []string{"src", "data-src", "data-original", "data-lazy-src"} {
		if v, ok := s.Attr(attr); ok {
			if v = strings.TrimSpace(v); v != "" && !strings.HasPrefix(v, "data:") {
				return v
			}
		}
	}
	return ""
}

// dimAttr parses a width/height attribute as pixels, or returns 1 when absent so
// images without sizes still compare equal rather than zeroing the area.
func dimAttr(s *goquery.Selection, attr string) int {
	v, ok := s.Attr(attr)
	if !ok {
		return 1
	}
	v = strings.TrimSuffix(strings.TrimSpace(v), "px")
	n, err := strconv.Atoi(v)
	if err != nil || n <= 0 {
		return 1
	}
	return n
}

func isVideoEmbed(src string) bool {
	src = strings.ToLower(src)
	return strings.Contains(src, "youtube.com") ||
		strings.Contains(src, "youtu.be") ||
		strings.Contains(src, "player.vimeo.com") ||
		strings.Contains(src, "dailymotion.com")
}

// largestSizedImage returns the largest image in scope that declares at least
// minW x minH pixels and does not look like a logo, icon, or avatar.
func largestSizedImage(scope *goquery.Selection, pageURL string, minW, minH int) string {
	var best string
	bestArea := 0
	scope.Find("img").Each(func(_ int, s *goquery.Selection) {
		src := imageSrc(s)
		if src == "" || isDecorative(s, src) {
			return
		}
		w, h := dimAttr(s, "width"), dimAttr(s, "height")
		if w < minW || h < minH {
			return
		}
		if area := w * h; area > bestArea {
			bestArea, best = area, src
		}
	})
	if best == "" {
		return ""
	}
	return urls.Resolve(pageURL, best)
}

func isDecorative(s *goquery.Selection, src string) bool {
	hint := strings.ToLower(src + " " + s.AttrOr("class", "") + " " + s.AttrOr("id", "") + " " + s.AttrOr("alt", ""))
	for _, w := range []string{"logo", "icon", "avatar", "sprite", "badge", "pixel", "spacer", "author"} {
		if strings.Contains(hint, w) {
			return true
		}
	}
	return false
}
