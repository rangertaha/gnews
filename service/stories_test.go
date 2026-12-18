// SPDX-License-Identifier: MIT

package service

import (
	"context"
	"testing"

	"connectrpc.com/connect"

	newspaper "github.com/rangertaha/gnews"
	pb "github.com/rangertaha/gnews/api/newspaper/v1"
)

func TestStoriesAndEntitiesRPC(t *testing.T) {
	s, st := newTestService(t, testConfig(t, "  []"))
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	c := rpcClient(t, s)
	ctx := context.Background()

	thune := []newspaper.Entity{{Text: "John Thune", Type: "PERSON", Count: 2}, {Text: "Senate", Type: "ORG", Count: 1}}
	var ids []uint
	for _, a := range []*newspaper.Article{
		{URL: "https://a.example/1", Title: "Senate passes the funding bill late Friday", Text: "x", Entities: thune},
		{URL: "https://b.example/2", Title: "Senate passes the funding bill on Friday", Text: "x", Entities: thune},
		{URL: "https://c.example/3", Title: "Storm closes schools across the coast", Text: "x"},
	} {
		rec, err := st.SaveArticle(a)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := st.AssignStory(rec, s.now()); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, rec.ID)
	}

	list, err := c.ListStories(ctx, &pb.ListStoriesRequest{Entity: "PERSON:john thune"})
	if err != nil {
		t.Fatal(err)
	}
	if len(list.GetStories()) != 1 || list.GetStories()[0].GetSources() != 2 || list.GetStories()[0].GetSites() != 2 {
		t.Fatalf("stories mentioning Thune: %v", list.GetStories())
	}
	all, err := c.ListStories(ctx, &pb.ListStoriesRequest{PageSize: 1, Order: pb.StoryOrder_STORY_ORDER_SOURCES})
	if err != nil || len(all.GetStories()) != 1 || all.GetStories()[0].GetSources() != 2 || all.GetNextPageToken() == "" {
		t.Fatalf("first page by sources: %v, %v", all, err)
	}
	next, err := c.ListStories(ctx, &pb.ListStoriesRequest{PageSize: 1, Order: pb.StoryOrder_STORY_ORDER_SOURCES, PageToken: all.GetNextPageToken()})
	if err != nil || len(next.GetStories()) != 1 || next.GetNextPageToken() != "" {
		t.Fatalf("second page: %v, %v", next, err)
	}

	got, err := c.GetStory(ctx, &pb.GetStoryRequest{Id: list.GetStories()[0].GetId()})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.GetStory().GetArticles()) != 2 || len(got.GetStory().GetEntities()) != 2 {
		t.Errorf("story: %d articles, %d entities", len(got.GetStory().GetArticles()), len(got.GetStory().GetEntities()))
	}
	if _, err := c.GetStory(ctx, &pb.GetStoryRequest{Id: 9999}); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("missing story: %v", err)
	}
	if _, err := c.ListStories(ctx, &pb.ListStoriesRequest{Topic: "nope"}); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("bad topic: %v", err)
	}

	arts, err := c.ListArticles(ctx, &pb.ListArticlesRequest{Entity: "Thune"})
	if err == nil && len(arts.GetArticles()) != 0 {
		t.Errorf("a bare surname matched without an alias: %d", len(arts.GetArticles()))
	}
	arts, err = c.ListArticles(ctx, &pb.ListArticlesRequest{Entity: "john thune", EntityType: "person"})
	if err != nil || len(arts.GetArticles()) != 2 {
		t.Fatalf("articles mentioning John Thune: %v, %v", arts, err)
	}

	ents, err := c.ListEntities(ctx, &pb.ListEntitiesRequest{Search: "thu", Type: "PERSON"})
	if err != nil || len(ents.GetEntities()) != 1 || ents.GetEntities()[0].GetArticles() != 2 {
		t.Fatalf("entities: %v, %v", ents, err)
	}
	typed, err := c.ListEntities(ctx, &pb.ListEntitiesRequest{Search: "PERSON:thune", Type: "person"})
	if err != nil || len(typed.GetEntities()) != 1 {
		t.Errorf("typed search with a type: %v, %v", typed, err)
	}
	lower, err := c.ListEntities(ctx, &pb.ListEntitiesRequest{Type: "person"})
	if err != nil || len(lower.GetEntities()) != 1 {
		t.Errorf("lower-case type: %v, %v", lower, err)
	}
	if _, err := c.ListEntities(ctx, &pb.ListEntitiesRequest{Type: "planet"}); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("bad type: %v", err)
	}
	top, err := c.ListEntities(ctx, &pb.ListEntitiesRequest{})
	if err != nil || len(top.GetEntities()) != 2 {
		t.Fatalf("top entities: %v, %v", top, err)
	}
	_ = ids
}
