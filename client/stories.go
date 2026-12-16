// SPDX-License-Identifier: MIT

package client

import (
	"context"
	"fmt"
	"time"

	pb "github.com/rangertaha/newspaper/api/newspaper/v1"
)

// Story is a group of saved articles about the same event: what a user
// reads. Its metrics change as articles join it.
type Story struct {
	ID          uint64
	Title       string
	Body        string // the AI-written summary, if written yet
	Language    string
	Model       string   // the model that wrote Body
	Unsupported []string // names and numbers in Body no source contains
	Flagged     bool
	Sources     int     // articles
	Sites       int     // distinct sites
	Languages   int     // distinct languages
	Words       int     // over its articles
	Matches     int     // watch matches over its articles
	Rate        float64 // articles per hour, first to last seen
	FirstSeen   time.Time
	LastSeen    time.Time
	UpdatedAt   time.Time
	Topics      []StoryTopic
	// Only from Story (one story):
	Articles []StoryArticle
	Entities []NamedEntity
}

// StoryArticle is one of a story's source articles.
type StoryArticle struct {
	ArticleID uint64
	URL       string
	Site      string
	Title     string
}

// StoryTopic is an IPTC Media Topic a story is tagged with.
type StoryTopic struct {
	Code  string   // e.g. "11000000"; qcode "medtop:" + Code
	Label string   // English label
	Path  []string // labels from the top-level topic down
	Rank  int      // 1 is the closest
	Score float32
}

// NamedEntity is a named entity across saved articles. The fields follow the
// schema newspaper and newspaper-rs share.
type NamedEntity struct {
	ID          uint64
	Name        string
	Type        string // PERSON, ORG, LOCATION, EVENT or MISC
	Title       string // role or position
	Description string
	Aliases     []string
	Meta        map[string]any
	Articles    int // articles that mention it
	Mentions    int
	FirstSeen   time.Time
	LastSeen    time.Time
}

// Story orders.
const (
	StoriesByRecent  = "recent"  // most recent article first (default)
	StoriesBySources = "sources" // most articles first
	StoriesByRate    = "rate"    // fastest-growing first
	StoriesBySites   = "sites"   // most sites first
)

var storyOrders = map[string]pb.StoryOrder{
	"":               pb.StoryOrder_STORY_ORDER_RECENT,
	StoriesByRecent:  pb.StoryOrder_STORY_ORDER_RECENT,
	StoriesBySources: pb.StoryOrder_STORY_ORDER_SOURCES,
	StoriesByRate:    pb.StoryOrder_STORY_ORDER_RATE,
	StoriesBySites:   pb.StoryOrder_STORY_ORDER_SITES,
}

// StoryOptions selects stories.
type StoryOptions struct {
	Search     string // words in the story's or an article's title
	Entity     string // its articles mention this entity: name, alias or "TYPE:name"
	Topic      string // IPTC topic code; topics under it count too
	Watch      string // a watch matched it: this one, or "*" for any
	Since      time.Time
	MinSources int
	MinSites   int
	Order      string // StoriesByRecent (default), StoriesBySources, StoriesByRate or StoriesBySites
	PageSize   int    // 1 to 500; 0 means 50
	PageToken  string
}

// StoryPage is one page of stories.
type StoryPage struct {
	Stories       []Story
	NextPageToken string // empty on the last page
}

func fromStory(s *pb.Story) Story {
	out := Story{ID: s.GetId(), Title: s.GetTitle(), Body: s.GetBody(), Language: s.GetLanguage(), Model: s.GetModel(),
		Unsupported: s.GetUnsupported(), Flagged: s.GetFlagged(), Sources: int(s.GetSources()), Sites: int(s.GetSites()),
		Languages: int(s.GetLanguages()), Words: int(s.GetWords()), Matches: int(s.GetMatches()), Rate: s.GetRate(),
		FirstSeen: toTime(s.GetFirstSeen()), LastSeen: toTime(s.GetLastSeen()), UpdatedAt: toTime(s.GetUpdatedAt())}
	for _, t := range s.GetTopics() {
		out.Topics = append(out.Topics, StoryTopic{Code: t.GetCode(), Label: t.GetLabel(), Path: t.GetPath(), Rank: int(t.GetRank()), Score: t.GetScore()})
	}
	for _, a := range s.GetArticles() {
		out.Articles = append(out.Articles, StoryArticle{ArticleID: a.GetArticleId(), URL: a.GetUrl(), Site: a.GetSite(), Title: a.GetTitle()})
	}
	for _, e := range s.GetEntities() {
		out.Entities = append(out.Entities, fromEntity(e))
	}
	return out
}

func fromEntity(e *pb.NamedEntity) NamedEntity {
	return NamedEntity{ID: e.GetId(), Name: e.GetName(), Type: e.GetType(), Title: e.GetTitle(), Description: e.GetDescription(),
		Aliases: e.GetAliases(), Meta: e.GetMeta().AsMap(), Articles: int(e.GetArticles()), Mentions: int(e.GetMentions()),
		FirstSeen: toTime(e.GetFirstSeen()), LastSeen: toTime(e.GetLastSeen())}
}

// Stories returns one page of stories.
func (c *Client) Stories(ctx context.Context, o StoryOptions) (*StoryPage, error) {
	order, ok := storyOrders[o.Order]
	if !ok {
		return nil, fmt.Errorf("%w: unknown story order %q", ErrInvalidArgument, o.Order)
	}
	r, err := c.rpc.ListStories(ctx, &pb.ListStoriesRequest{Search: o.Search, Entity: o.Entity, Topic: o.Topic, Watch: o.Watch,
		Since: toTimestamp(o.Since), MinSources: int32(min(max(o.MinSources, 0), 1<<20)), MinSites: int32(min(max(o.MinSites, 0), 1<<20)),
		Order: order, PageSize: int32(min(max(o.PageSize, 0), 1<<20)), PageToken: o.PageToken})
	if err != nil {
		return nil, convert(err)
	}
	out := &StoryPage{NextPageToken: r.GetNextPageToken()}
	for _, s := range r.GetStories() {
		out.Stories = append(out.Stories, fromStory(s))
	}
	return out, nil
}

// Story returns one story with its articles, topics and entities.
func (c *Client) Story(ctx context.Context, id uint64) (*Story, error) {
	r, err := c.rpc.GetStory(ctx, &pb.GetStoryRequest{Id: id})
	if err != nil {
		return nil, convert(err)
	}
	s := fromStory(r.GetStory())
	return &s, nil
}

// Entities returns named entities: those whose name or an alias contains
// search ("TYPE:part" narrows the type), or with search empty the most
// mentioned since since (zero: the last week), of type typ if given.
func (c *Client) Entities(ctx context.Context, search, typ string, since time.Time, limit int) ([]NamedEntity, error) {
	r, err := c.rpc.ListEntities(ctx, &pb.ListEntitiesRequest{Search: search, Type: typ, Since: toTimestamp(since),
		PageSize: int32(min(max(limit, 0), 1<<20))})
	if err != nil {
		return nil, convert(err)
	}
	out := make([]NamedEntity, len(r.GetEntities()))
	for i, e := range r.GetEntities() {
		out[i] = fromEntity(e)
	}
	return out, nil
}
