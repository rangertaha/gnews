// SPDX-License-Identifier: MIT

package service

import (
	"context"
	"errors"
	"strings"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/structpb"

	pb "github.com/rangertaha/newspaper/api/newspaper/v1"
	"github.com/rangertaha/newspaper/internal/iptc"
	"github.com/rangertaha/newspaper/store"
)

// storyProto converts a story; topics may be nil.
func storyProto(st *store.Story, topics []store.StoryTopic) *pb.Story {
	out := &pb.Story{
		Id: uint64(st.ID), Title: st.Title, Body: st.Body, Language: st.Language, Model: st.Model,
		Unsupported: st.Unsupported, Flagged: st.Flagged, Sources: int32(st.Sources), Sites: int32(st.Sites),
		Languages: int32(st.Languages), Words: int32(min(st.Words, 1<<31-1)), Matches: int32(st.Matches),
		Rate: st.Rate, FirstSeen: ts(st.FirstSeen), LastSeen: ts(st.LastSeen), UpdatedAt: ts(st.UpdatedAt),
	}
	for _, t := range topics {
		out.Topics = append(out.Topics, topicProto(t))
	}
	return out
}

func topicProto(t store.StoryTopic) *pb.StoryTopic {
	out := &pb.StoryTopic{Code: t.Code, Rank: int32(t.Rank), Score: t.Score}
	for _, p := range iptc.Path(t.Code) {
		out.Path = append(out.Path, p.Label["en"])
	}
	if n := len(out.Path); n > 0 {
		out.Label = out.Path[n-1]
	}
	return out
}

func entityProto(e *store.Entity) *pb.NamedEntity {
	out := &pb.NamedEntity{Id: uint64(e.ID), Name: e.Name, Type: e.Type, Articles: int32(e.Articles),
		Mentions: int32(e.Mentions), FirstSeen: ts(e.FirstSeen.Time), LastSeen: ts(e.LastSeen.Time),
		Title: e.Title, Description: e.Description, Aliases: e.Aliases}
	if len(e.Meta) > 0 {
		if m, err := structpb.NewStruct(e.Meta); err == nil {
			out.Meta = m
		}
	}
	return out
}

// topicCodes is code and every topic under it.
func topicCodes(code string) []string {
	out := []string{code}
	for _, t := range iptc.Topics() {
		for _, p := range iptc.Path(t.Code) {
			if p.Code == code && t.Code != code {
				out = append(out, t.Code)
				break
			}
		}
	}
	return out
}

func (g *rpcAPI) ListStories(_ context.Context, req *pb.ListStoriesRequest) (*pb.ListStoriesResponse, error) {
	q := store.StoryQuery{Search: req.GetSearch(), Entity: req.GetEntity(), Watch: req.GetWatch(),
		MinSources: int(req.GetMinSources()), MinSites: int(req.GetMinSites())}
	if c := req.GetTopic(); c != "" {
		if _, ok := iptc.Get(c); !ok {
			return nil, newError(connect.CodeInvalidArgument, "topic is not an IPTC Media Topic code")
		}
		q.TopicCodes = topicCodes(c)
	}
	var err error
	if q.Limit, err = pageSize(req.GetPageSize(), 50, 500); err != nil {
		return nil, err
	}
	if q.Offset, err = parsePageToken(req.GetPageToken()); err != nil {
		return nil, err
	}
	if req.GetSince() != nil {
		q.Since = req.GetSince().AsTime()
	}
	switch req.GetOrder() {
	case pb.StoryOrder_STORY_ORDER_UNSPECIFIED, pb.StoryOrder_STORY_ORDER_RECENT:
		q.Order = "recent"
	case pb.StoryOrder_STORY_ORDER_SOURCES:
		q.Order = "sources"
	case pb.StoryOrder_STORY_ORDER_RATE:
		q.Order = "rate"
	case pb.StoryOrder_STORY_ORDER_SITES:
		q.Order = "sites"
	default:
		return nil, newError(connect.CodeInvalidArgument, "order is not valid")
	}
	// One more than a page tells whether another page follows.
	page := q.Limit
	q.Limit++
	stories, err := g.s.store.FindStories(q)
	if err != nil {
		return nil, g.rpcError(err)
	}
	out := &pb.ListStoriesResponse{}
	if len(stories) > page {
		stories = stories[:page]
		out.NextPageToken = pageToken(q.Offset + page)
	}
	ids := make([]uint, len(stories))
	for i := range stories {
		ids[i] = stories[i].ID
	}
	topics, err := g.s.store.StoryTopicsFor(ids)
	if err != nil {
		return nil, g.rpcError(err)
	}
	for i := range stories {
		out.Stories = append(out.Stories, storyProto(&stories[i], topics[stories[i].ID]))
	}
	return out, nil
}

func (g *rpcAPI) GetStory(_ context.Context, req *pb.GetStoryRequest) (*pb.GetStoryResponse, error) {
	if req.GetId() == 0 {
		return nil, newError(connect.CodeInvalidArgument, "id is required")
	}
	id := uint(req.GetId())
	st, err := g.s.store.GetStory(id)
	if errors.Is(err, store.ErrStoryNotFound) {
		return nil, newError(connect.CodeNotFound, "no such story")
	} else if err != nil {
		return nil, g.rpcError(err)
	}
	topics, err := g.s.store.StoryTopics(id)
	if err != nil {
		return nil, g.rpcError(err)
	}
	out := storyProto(st, topics)
	srcs, err := g.s.store.StorySources(id)
	if err != nil {
		return nil, g.rpcError(err)
	}
	for _, a := range srcs {
		out.Articles = append(out.Articles, &pb.StoryArticle{ArticleId: uint64(a.ArticleID), Url: a.URL, Site: a.Site, Title: a.Title})
	}
	ents, err := g.s.store.StoryEntities(id, 20)
	if err != nil {
		return nil, g.rpcError(err)
	}
	for i := range ents {
		out.Entities = append(out.Entities, entityProto(&ents[i]))
	}
	return &pb.GetStoryResponse{Story: out}, nil
}

func (g *rpcAPI) ListEntities(_ context.Context, req *pb.ListEntitiesRequest) (*pb.ListEntitiesResponse, error) {
	limit, err := pageSize(req.GetPageSize(), 50, 500)
	if err != nil {
		return nil, err
	}
	typ := strings.ToUpper(strings.TrimSpace(req.GetType()))
	switch typ {
	case "", "PERSON", "ORG", "LOCATION", "EVENT", "MISC":
	default:
		return nil, newError(connect.CodeInvalidArgument, "type must be PERSON, ORG, LOCATION, EVENT or MISC")
	}
	var ents []store.Entity
	if search := req.GetSearch(); search != "" {
		// A search already written as TYPE:name keeps its own type.
		if _, t := store.ParseEntityQuery(search); typ != "" && t == "" {
			search = typ + ":" + search
		}
		ents, err = g.s.store.FindEntities(search, limit)
	} else {
		since := g.s.now().AddDate(0, 0, -7)
		if req.GetSince() != nil {
			since = req.GetSince().AsTime()
		}
		ents, err = g.s.store.TopEntities(typ, since, limit)
	}
	if err != nil {
		return nil, g.rpcError(err)
	}
	out := &pb.ListEntitiesResponse{}
	for i := range ents {
		out.Entities = append(out.Entities, entityProto(&ents[i]))
	}
	return out, nil
}
