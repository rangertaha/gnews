// SPDX-License-Identifier: MIT

package service

import (
	"context"
	"testing"
	"time"

	newspaper "github.com/rangertaha/gnews"
	"github.com/rangertaha/gnews/store"
)

func TestExpireArticles(t *testing.T) {
	s, st := newTestService(t, testConfig(t, "  []\narticles: {ttl: 30d}"))
	save := func(u string) *store.Article {
		a, err := st.SaveArticle(&newspaper.Article{URL: u, Title: "T " + u, Text: "Body."})
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	plain := save("https://a.example/plain")
	starred := save("https://a.example/starred")
	matched := save("https://a.example/matched")
	if err := st.SetFlags(starred.ID, nil, ptrBool(true)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.RecordMatches(matched, 0, []store.Match{{Watch: "w"}}, time.Now()); err != nil {
		t.Fatal(err)
	}

	// Within the TTL nothing goes.
	if n, err := s.ExpireArticles(context.Background()); err != nil || n != 0 {
		t.Fatalf("fresh: removed %d, %v", n, err)
	}
	// 31 days on, the plain one goes; starred and matched ones stay.
	s.now = func() time.Time { return time.Now().Add(31 * 24 * time.Hour) }
	if n, err := s.ExpireArticles(context.Background()); err != nil || n != 1 {
		t.Fatalf("expired: removed %d, %v", n, err)
	}
	if _, err := st.GetArticleByID(plain.ID); err == nil {
		t.Error("plain article kept")
	}
	for _, a := range []*store.Article{starred, matched} {
		if _, err := st.GetArticleByID(a.ID); err != nil {
			t.Errorf("%s removed: %v", a.URL, err)
		}
	}
	// Without the exemptions they go too.
	no := false
	s.conf().Articles.KeepStarred, s.conf().Articles.KeepMatched = &no, &no
	if n, err := s.ExpireArticles(context.Background()); err != nil || n != 2 {
		t.Fatalf("no exemptions: removed %d, %v", n, err)
	}
}

func TestArticlesTTLConfig(t *testing.T) {
	cfg := testConfig(t, "  []")
	if cfg.Articles.TTL.D() != 90*24*time.Hour || !*cfg.Articles.KeepStarred || !*cfg.Articles.KeepMatched {
		t.Errorf("defaults: %+v", cfg.Articles)
	}
	if off := testConfig(t, "  []\narticles: {ttl: \"off\"}"); off.Articles.TTL != DurationOff {
		t.Errorf("off: %v", off.Articles.TTL)
	}
}
