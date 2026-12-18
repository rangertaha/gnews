// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/rangertaha/newspaper"
	"github.com/rangertaha/newspaper/store"
)

func saveWith(t *testing.T, st *store.Store, url, title string, ents ...newspaper.Entity) {
	t.Helper()
	a := newspaper.NewArticle(url)
	a.Title, a.Text, a.Entities = title, "Some text about it.", ents
	r, err := st.SaveArticle(a)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AssignStory(r, time.Now()); err != nil {
		t.Fatal(err)
	}
}

// checkEdits runs the editing tools on a session over st, local or
// through a server.
func checkEdits(t *testing.T, st *store.Store, call func(name string, args, out any) string) {
	t.Helper()
	saveWith(t, st, "https://e.example/1", "Talks resume", newspaper.Entity{Text: "Keir Starmer", Type: "PERSON", Count: 2})
	saveWith(t, st, "https://e.example/2", "Talks go on", newspaper.Entity{Text: "Kier Starmer", Type: "PERSON", Count: 1},
		newspaper.Entity{Text: "Daily Report", Type: "PERSON", Count: 1})
	var found findEntitiesOut
	if e := call("find_entities", map[string]any{"search": "starmer"}, &found); e != "" {
		t.Fatal(e)
	}
	ids := map[string]uint64{}
	for _, e := range found.Entities {
		ids[e.Name] = e.ID
	}
	keep, drop := ids["Keir Starmer"], ids["Kier Starmer"]
	if keep == 0 || drop == 0 {
		t.Fatalf("entities: %+v", found.Entities)
	}

	var ent namedEntityOut
	if e := call("update_entity", map[string]any{"id": keep, "title": "Prime Minister", "add_aliases": []string{"PM Starmer"},
		"meta": map[string]any{"wikidata": "Q6383386"}}, &ent); e != "" {
		t.Fatal(e)
	}
	if ent.Title != "Prime Minister" || ent.Meta["wikidata"] != "Q6383386" || len(ent.Aliases) != 1 {
		t.Errorf("updated: %+v", ent)
	}
	if e := call("update_entity", map[string]any{"id": keep, "type": "WHAT"}, nil); e == "" {
		t.Error("a bad type was taken")
	}
	if e := call("update_entity", map[string]any{"id": drop, "name": "Keir Starmer"}, nil); e == "" {
		t.Error("a rename onto another entity was taken")
	}
	if e := call("merge_entities", map[string]any{"keep_id": keep, "drop_id": drop}, &ent); e != "" {
		t.Fatal(e)
	}
	if ent.Articles != 2 {
		t.Errorf("merged: %+v", ent)
	}
	if e := call("get_entity", map[string]any{"id": drop}, nil); e == "" {
		t.Error("the dropped entity is still there")
	}

	junk := ids["Daily Report"]
	if junk == 0 {
		var all findEntitiesOut
		call("find_entities", map[string]any{"search": "daily"}, &all)
		if len(all.Entities) != 1 {
			t.Fatalf("daily: %+v", all)
		}
		junk = all.Entities[0].ID
	}
	var del deletedOut
	if e := call("delete_entity", map[string]any{"id": junk}, &del); e != "" || !del.Deleted {
		t.Fatalf("delete_entity: %s %+v", e, del)
	}

	var stories searchStoriesOut
	if e := call("search_stories", map[string]any{}, &stories); e != "" || len(stories.Stories) == 0 {
		t.Fatalf("stories: %s %+v", e, stories)
	}
	sid := stories.Stories[0].ID
	var story storyOut
	if e := call("update_story", map[string]any{"id": sid, "title": "Starmer talks", "flagged": false}, &story); e != "" {
		t.Fatal(e)
	}
	if story.Title != "Starmer talks" {
		t.Errorf("story: %+v", story)
	}
	if e := call("delete_story", map[string]any{"id": sid}, &del); e != "" || !del.Deleted {
		t.Fatalf("delete_story: %s", e)
	}

	var flags articleFlagsOut
	if e := call("update_article", map[string]any{"url": "https://e.example/1", "starred": true}, &flags); e != "" || !flags.Starred || flags.Read {
		t.Fatalf("update_article: %s %+v", e, flags)
	}
	var sites listSitesOut
	if e := call("list_sites", map[string]any{}, &sites); e != "" || len(sites.Sites) != 1 || sites.Sites[0].Articles != 2 {
		t.Fatalf("sites: %s %+v", e, sites)
	}
	if e := call("delete_article", map[string]any{"url": "https://e.example/2"}, &del); e != "" || !del.Deleted {
		t.Fatalf("delete_article: %s", e)
	}
	if e := call("list_sites", map[string]any{}, &sites); e != "" || sites.Sites[0].Articles != 1 {
		t.Fatalf("sites after delete: %+v", sites)
	}
	var runs listRunsOut
	if e := call("list_runs", map[string]any{}, &runs); e != "" {
		t.Fatal(e)
	}
	var fails listFailuresOut
	if e := call("list_failures", map[string]any{"limit": 5}, &fails); e != "" {
		t.Fatal(e)
	}
}

func TestMCPEditLocal(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "e.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	cs := mcpSessionWith(t, st)
	checkEdits(t, st, func(name string, args, out any) string {
		if res := callTool(t, cs, name, args, out); res.IsError {
			return errorText(res)
		}
		return ""
	})
}

func TestMCPEditServer(t *testing.T) {
	url, st := newsServer(t)
	cs := mcpPoolSession(t, fmt.Sprintf("servers:\n  - {name: home, url: %q}\n", url))
	checkEdits(t, st, func(name string, args, out any) string {
		if m, ok := args.(map[string]any); ok && name != "find_entities" && name != "search_stories" {
			m["server"] = "home"
		}
		if res := callTool(t, cs, name, args, out); res.IsError {
			return errorText(res)
		}
		return ""
	})
}

// checkReview: one-word people are listed for review with next steps,
// and an entity edited by hand drops off the list.
func checkReview(t *testing.T, st *store.Store, call func(name string, args, out any) string) {
	t.Helper()
	saveWith(t, st, "https://r.example/1", "Vote today", newspaper.Entity{Text: "Starmer", Type: "PERSON", Count: 3},
		newspaper.Entity{Text: "Jordan", Type: "PERSON", Count: 1})
	saveWith(t, st, "https://r.example/2", "Border talks", newspaper.Entity{Text: "Jordan", Type: "LOCATION", Count: 2})
	var found findEntitiesOut
	if e := call("find_entities", map[string]any{"review": true}, &found); e != "" {
		t.Fatal(e)
	}
	why := map[string][]string{}
	var jordan uint64
	for _, e := range found.Entities {
		why[e.Name+"/"+e.Type] = e.Review
		if e.Name == "Jordan" && e.Type == "PERSON" {
			jordan = e.ID
		}
	}
	if !slices.Contains(why["Starmer/PERSON"], store.ReviewShortPerson) || !slices.Contains(why["Jordan/LOCATION"], store.ReviewTwoTypes) {
		t.Fatalf("review: %+v", why)
	}
	if len(found.NextSteps) == 0 {
		t.Error("no next_steps")
	}
	if e := call("update_entity", map[string]any{"id": jordan, "type": "LOCATION"}, nil); e == "" {
		t.Error("a retype onto another entity was taken")
	}
	var ent namedEntityOut
	if e := call("update_entity", map[string]any{"id": jordan, "meta": map[string]any{"checked_by": "agent"}}, &ent); e != "" {
		t.Fatal(e)
	}
	if len(ent.Review) != 0 || ent.Meta["checked"] == nil {
		t.Errorf("checked entity: %+v", ent)
	}
	found = findEntitiesOut{}
	if e := call("entities_to_review", map[string]any{}, &found); e != "" || len(found.Entities) == 0 {
		t.Fatalf("entities_to_review: %s %+v", e, found)
	}
	for _, e := range found.Entities {
		if e.ID == jordan {
			t.Error("a checked entity is still listed for review")
		}
	}
}

func TestMCPReviewLocal(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "r.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	cs := mcpSessionWith(t, st)
	checkReview(t, st, func(name string, args, out any) string {
		if res := callTool(t, cs, name, args, out); res.IsError {
			return errorText(res)
		}
		return ""
	})
	ctx := context.Background()
	if !strings.Contains(cs.InitializeResult().Instructions, "review_entities") {
		t.Error("the instructions do not offer the review prompts")
	}
	for name, args := range map[string]map[string]string{"review_entities": {"limit": "5", "type": "person"}, "review_stories": {}} {
		r, err := cs.GetPrompt(ctx, &mcp.GetPromptParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if text := r.Messages[0].Content.(*mcp.TextContent).Text; !strings.Contains(text, "update_") {
			t.Errorf("%s: %s", name, text)
		}
	}
	if _, err := cs.GetPrompt(ctx, &mcp.GetPromptParams{Name: "review_entities", Arguments: map[string]string{"type": "THING"}}); err == nil {
		t.Error("a bad type was taken")
	}
}

func TestMCPReviewServer(t *testing.T) {
	url, st := newsServer(t)
	cs := mcpPoolSession(t, fmt.Sprintf("servers:\n  - {name: home, url: %q}\n", url))
	checkReview(t, st, func(name string, args, out any) string {
		if m, ok := args.(map[string]any); ok && name != "find_entities" {
			m["server"] = "home"
		}
		if res := callTool(t, cs, name, args, out); res.IsError {
			return errorText(res)
		}
		return ""
	})
}
