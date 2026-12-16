// SPDX-License-Identifier: MIT

package extractors

import (
	"fmt"
	"strings"
	"testing"

	"github.com/PuerkitoBio/goquery"

	"github.com/rangertaha/newspaper/internal/learn"
	"github.com/rangertaha/newspaper/internal/stopwords"
)

func density(t *testing.T, page string) string {
	t.Helper()
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(page))
	if err != nil {
		t.Fatal(err)
	}
	return Density(doc, stopwords.For("en"), Options{MinWordCount: 10, MinSentenceLength: 3}).Text
}

const prose = "The committee said that it would review all of the evidence before it made any decision about the future of the program."

// A live blog or ranked list keeps its entries in <li> items, each with an
// inline link. The goose link score grows with the number of links, so the
// whole list must not be judged by it.
func TestDensityKeepsListOfProseItems(t *testing.T) {
	var b strings.Builder
	b.WriteString("<html><body><article><div class=body>")
	for i := 0; i < 4; i++ {
		b.WriteString("<p>" + prose + "</p>")
	}
	b.WriteString("<ul class=posts>")
	for i := 0; i < 20; i++ {
		fmt.Fprintf(&b, `<li><h2>Update</h2><p>Later in the day <a href="/x">the city officials</a> said that they were still waiting for the results of count %d and that more news would come.</p></li>`, i)
	}
	b.WriteString("</ul></div></article></body></html>")

	text := density(t, b.String())
	if got := strings.Count(text, "still waiting for the results"); got != 20 {
		t.Fatalf("kept %d of 20 list entries:\n%s", got, text)
	}
}

func TestDensityKeepsLinkListOut(t *testing.T) {
	var b strings.Builder
	b.WriteString("<html><body><article><div class=body>")
	for i := 0; i < 4; i++ {
		b.WriteString("<p>" + prose + "</p>")
	}
	b.WriteString("<ul>")
	for i := 0; i < 6; i++ {
		b.WriteString(`<li><p><a href="/a">Read the other story about the vote in the city</a></p></li>`)
	}
	b.WriteString("</ul></div></article></body></html>")

	if text := density(t, b.String()); strings.Contains(text, "Read the other story") {
		t.Fatalf("link list leaked into the body:\n%s", text)
	}
}

func TestDensitySeparatesBrLines(t *testing.T) {
	page := "<html><body><div>" + strings.Repeat("<p>"+prose+"</p>", 3) +
		"<p>" + prose + "<br>Second line of the same paragraph is here.</p></div></body></html>"
	text := density(t, page)
	if strings.Contains(text, "program.Second") {
		t.Fatalf("<br> glued words together:\n%s", text)
	}
	if !strings.Contains(text, "program. Second line") {
		t.Fatalf("missing br-separated line:\n%s", text)
	}
}

// The subtitle between the headline and the body repeats the story; it is
// not part of the article text.
func TestDensityDropsDek(t *testing.T) {
	page := `<html><body><article><header><h1>Headline</h1>` +
		`<p class="content-dek">This is the subtitle that tells you what the story is about in one line.</p></header>` +
		`<div class="body">` + strings.Repeat("<p>"+prose+"</p>", 4) + `</div></article></body></html>`
	if text := density(t, page); strings.Contains(text, "subtitle") || !strings.Contains(text, "committee") {
		t.Fatalf("text = %q", text)
	}
}

// A list next to the chosen body keeps each entry's heading with its text.
func TestDensityKeepsHeadingsOfSiblingEntries(t *testing.T) {
	var b strings.Builder
	b.WriteString(`<html><body><article><div class="intro">` + strings.Repeat("<p>"+prose+"</p>", 3) + `</div><ol>`)
	for _, h := range []string{"First Trail", "Second Trail"} {
		b.WriteString(`<li><h2>` + h + `</h2><p>This is a walk that you can do in a morning, and there are views of the valley from the top of it.</p></li>`)
	}
	b.WriteString(`</ol><section class="more"><h2>More stories</h2><div><a href="/x">Another story</a></div></section></article></body></html>`)
	text := density(t, b.String())
	for _, want := range []string{"First Trail", "Second Trail"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing heading %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "More stories") {
		t.Errorf("heading without prose kept:\n%s", text)
	}
}

func TestDensityDropsNewsletterSignup(t *testing.T) {
	page := `<html><body><main><div class="body">` + strings.Repeat("<p>"+prose+"</p>", 4) + `</div>` +
		`<section class="newsletter-signup"><p>Sign up for our newsletter to get the best of the stories that we write sent to you every week.</p></section></main></body></html>`
	if text := density(t, page); strings.Contains(text, "Sign up") {
		t.Fatalf("signup kept:\n%s", text)
	}
}

// A reader comment longer than the article must not be taken for it.
func TestDensitySkipsComments(t *testing.T) {
	long := strings.Repeat(prose+" ", 12)
	page := `<html><body><div id=content>
<div class="entry-single"><p>The mayor said on Monday that the city would open three new libraries before the end of the year.</p>
<p>` + prose + `</p></div>
<div id=comments><ul class=commentlist><li id=comment-17 class=comment><div class=comment_entry>
<p>` + long + `</p><p>` + long + `</p></div></li></ul></div></div></body></html>`
	got := density(t, page)
	if !strings.Contains(got, "three new libraries") || strings.Count(got, "committee") > 1 {
		t.Errorf("took the comment:\n%s", got)
	}
	// With nothing but comments, the comments are the text.
	only := `<html><body><div id=comments><div class=comment><p>` + long + `</p></div></div></body></html>`
	if got := density(t, only); !strings.Contains(got, "committee") {
		t.Errorf("comment-only page: %q", got)
	}
	// Words that only mention comments don't count.
	for w, want := range map[string]bool{"comments": true, "comment-130264": true, "commentlist": true, "disqus_thread": true,
		"comments-open": false, "comment-count": false, "commentary": false} {
		if commentToken.MatchString(w) != want {
			t.Errorf("commentToken(%q) = %v", w, !want)
		}
	}
}

func TestDensityDropsAuthorBox(t *testing.T) {
	page := `<html><body><div class="entry-content"><p>The mayor said on Monday that the city would open three new libraries before the end of the year.</p>
<p>` + prose + `</p><div class="authorsure-author-box"><p>Jane Roe is the paper's senior editor and the host of a weekly podcast about the city and its people.</p></div></div></body></html>`
	got := density(t, page)
	if strings.Contains(got, "Jane Roe") || !strings.Contains(got, "libraries") {
		t.Errorf("text:\n%s", got)
	}
}

// A standfirst written as loose text in the article's container, before the
// first paragraph, is article text.
func TestLearnedKeepsLooseStandfirst(t *testing.T) {
	page := `<html><body><nav><a href="/">Home</a> <a href="/games">Games</a></nav>
<div class="post">When non-gamers get on your case about sitting around with the game pad all night long, show them this sobering look at the problems that affect us.
<p>As tongue-in-cheek as many of these entries are, a couple of them hit amazingly close to home for anyone who has spent a long night with a controller in their hands and a cold drink by the side.</p>
<p>Not the first one, of course. That has never happened to me at all, and it never will, because I am always very careful about where I put my things when the evening is over.</p>
</div><div class="byline">By Staff on Dec 15</div></body></html>`
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(page))
	if err != nil {
		t.Fatal(err)
	}
	ctx := NewBodyContext(doc, stopwords.For("en"), Options{MinWordCount: 10, MinSentenceLength: 3})
	r := LearnedText(ctx, learn.NewModel(), 2)
	if !strings.HasPrefix(r.Text, "When non-gamers") || !strings.Contains(r.Text, "Not the first one") {
		t.Errorf("text = %q", r.Text)
	}
	if strings.Contains(r.Text, "By Staff") {
		t.Errorf("kept the byline: %q", r.Text)
	}
}

func TestDedupeParts(t *testing.T) {
	got := dedupeParts([]string{"A caption under the photo of the eclipse.", "Body one.",
		"A caption under the photo of the eclipse.", "He said: “Just got the word from the vendor today.”",
		"Quote: He said: “Just got the word from the vendor today.” And more after it."})
	want := []string{"A caption under the photo of the eclipse.", "Body one.",
		"Quote: He said: “Just got the word from the vendor today.” And more after it."}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("got %q", got)
	}
	// A list's text is all in its items: the items stay, the list goes.
	got = dedupeParts([]string{"The first item of the list is here. The second item of the list is here.",
		"The first item of the list is here.", "The second item of the list is here."})
	want = []string{"The first item of the list is here.", "The second item of the list is here."}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("got %q", got)
	}
}

// A page with no paragraphs, its story in spans between <br>s (old Blogger
// themes), still yields its text.
func TestLearnedReadsPageWithoutParagraphs(t *testing.T) {
	var body strings.Builder
	for i := range 6 {
		fmt.Fprintf(&body, `<span style="font-family: Arial">Part %d of the update brings sharing to the desktop client, and the editor now has new effects that many of our users asked for.</span><br /><br />`, i)
	}
	html := `<html><body><div id="nav"><a href="/">Home</a> <a href="/about">About</a> <a href="/archive">Archive</a></div>
		<div class="post"><h3>Picasa 3.9 is out</h3><div class="post-body">` + body.String() + `</div></div>
		<div class="sidebar"><a href="/a">Older posts</a> <a href="/b">Labels</a></div></body></html>`
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(html))
	if err != nil {
		t.Fatal(err)
	}
	res := Learned(doc, stopwords.For("en"), learn.BodyModel(), AddThreshold, Options{MinWordCount: 10, MinSentenceLength: 3})
	if !strings.Contains(res.Text, "Part 0 of the update") || !strings.Contains(res.Text, "Part 5 of the update") || strings.Contains(res.Text, "Older posts") {
		t.Errorf("text = %q", res.Text)
	}
}

// A comment form's CAPTCHA help (in hidden boxes under a prefixed comments
// id, as TypePad blogs have) is never taken for the article.
func TestCaptchaIsNotTheArticle(t *testing.T) {
	var post strings.Builder
	for i := range 5 {
		fmt.Fprintf(&post, `Item %d: the storage gateway is now generally available, and it supports cached volumes for all of our users.<br /><br />`, i)
	}
	html := `<html><body><div class="entry-body">` + post.String() + `</div>
		<div id="atp-comments"><div id="comment-captcha" class="hiddenBox">
		<p>The letters and numbers you entered did not match the image. Please try again and then post it.</p>
		<p>As a final step before posting your comment, enter the letters and numbers you see in the image below.</p></div></div></body></html>`
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(html))
	if err != nil {
		t.Fatal(err)
	}
	res := Learned(doc, stopwords.For("en"), learn.BodyModel(), AddThreshold, Options{MinWordCount: 10, MinSentenceLength: 3})
	if strings.Contains(res.Text, "letters and numbers") || !strings.Contains(res.Text, "Item 0: the storage gateway") {
		t.Errorf("text = %q", res.Text)
	}
}

// A story with no paragraphs above a long comment thread (Slashdot) is
// read from its own container, not lost to the comments.
func TestFallbackIgnoresCommentThread(t *testing.T) {
	var comments strings.Builder
	for i := range 20 {
		fmt.Fprintf(&comments, `<div class="commentBody"><p>Comment %d: I think that the new connector is a bad idea for all of the accessories that we have bought over the years.</p></div>`, i)
	}
	html := `<html><body><article><div class="body"><div id="text-1" class="p">jones_supa writes <i>"Two sources have told Reuters that the new phone will drop the classic wide dock connector used in the company's gadgets for the best part of a decade in favor of a smaller one."</i></div></div></article>
		<div id="comments">` + comments.String() + `</div></body></html>`
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(html))
	if err != nil {
		t.Fatal(err)
	}
	res := Learned(doc, stopwords.For("en"), learn.BodyModel(), AddThreshold, Options{MinWordCount: 10, MinSentenceLength: 3})
	if !strings.Contains(res.Text, "drop the classic wide dock connector") || strings.Contains(res.Text, "Comment 3:") {
		t.Errorf("text = %q", res.Text)
	}
}

// WordPress's comment list (ol.commentlist, li#comment-123) inside the
// article's container is cleaned out with the rest of the junk.
func TestCleanRemovesCommentList(t *testing.T) {
	long := strings.Repeat("I had to sleep without earplugs the other night and it was the loudest and longest night of my life. ", 4)
	page := `<html><body><div id=content><div class=post>` + strings.Repeat("<p>"+prose+"</p>", 3) + `</div>
<div id=commentblock><ol class=commentlist><li id=comment-1049827><div class=commenttext><p>I'm with you, ` + long + `</p></div></li></ol></div></div></body></html>`
	if got := density(t, page); strings.Contains(got, "I'm with you") || !strings.Contains(got, "committee") {
		t.Errorf("kept the comment list:\n%s", got)
	}
}

// A short post the page marks as its body (hAtom's entry-content) wins
// over a longer sidebar bio the density heuristic prefers.
func TestMarkedBodyBeatsSidebar(t *testing.T) {
	bio := strings.Repeat("Paul is a prolific blogger, maker, writer and ukulele player living in Durham with four dogs and a lawn. ", 5)
	page := `<html><body><div class=main><div class=post><h3>This is Not a Photograph</h3>
<div class="post-body entry-content">No matter how long I stare at this, I still can't believe this is a pencil drawing. Mind blown.</div></div></div>
<div class=sidebar><h2>Who is the Dude?</h2><p>` + bio + `</p><p>` + bio + `</p></div></body></html>`
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(page))
	if err != nil {
		t.Fatal(err)
	}
	res := Learned(doc, stopwords.For("en"), learn.BodyModel(), AddThreshold, Options{MinWordCount: 10, MinSentenceLength: 3})
	if !strings.Contains(res.Text, "pencil drawing") || strings.Contains(res.Text, "ukulele") {
		t.Errorf("text = %q", res.Text)
	}
}

// Paragraphs marked one by one (itemprop="articleBody" on each <p>) mark
// their common container; several marked containers mark nothing.
func TestMarkedBody(t *testing.T) {
	for _, c := range []struct {
		page, want string
	}{
		{`<div id=story><p itemprop="articleBody">One.</p><div class=ad>x</div><p itemprop="articleBody">Two.</p></div>`, "story"},
		{`<div class=entry-content id=a>One.</div><div class=entry-content id=b>Two.</div>`, ""},
		{`<div itemprop="articleBody" id=only>One.</div>`, "only"},
	} {
		doc, err := goquery.NewDocumentFromReader(strings.NewReader("<html><body>" + c.page + "</body></html>"))
		if err != nil {
			t.Fatal(err)
		}
		got := ""
		if n := markedBody(doc); n != nil {
			for _, a := range n.Attr {
				if a.Key == "id" {
					got = a.Val
				}
			}
		}
		if got != c.want {
			t.Errorf("%s: marked %q, want %q", c.page, got, c.want)
		}
	}
}
