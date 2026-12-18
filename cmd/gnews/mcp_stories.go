// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/rangertaha/newspaper/client"
	"github.com/rangertaha/newspaper/internal/iptc"
	"github.com/rangertaha/newspaper/store"
)

type searchStoriesIn struct {
	Server     string `json:"server,omitempty" jsonschema:"one server's name from list_servers; default: every server"`
	Search     string `json:"search,omitempty" jsonschema:"words that must all appear in the story's or one of its articles' titles"`
	Entity     string `json:"entity,omitempty" jsonschema:"only stories whose articles mention this named entity: a name, an alias, or TYPE:name (see find_entities)"`
	Topic      string `json:"topic,omitempty" jsonschema:"only stories tagged with this IPTC Media Topic code or one under it, e.g. 11000000 (politics)"`
	Watch      string `json:"watch,omitempty" jsonschema:"only stories a watch matched: its name, or * for any (see list_watches)"`
	Since      string `json:"since,omitempty" jsonschema:"only stories with an article on or after YYYY-MM-DD"`
	MinSources int    `json:"min_sources,omitempty" jsonschema:"at least this many articles"`
	MinSites   int    `json:"min_sites,omitempty" jsonschema:"at least this many different sites"`
	Order      string `json:"order,omitempty" jsonschema:"recent (default): latest article first; sources: most articles; rate: fastest-growing; sites: most sites"`
	Limit      int    `json:"limit,omitempty" jsonschema:"maximum results (default 20)"`
}

type storyTopicOut struct {
	Code  string   `json:"code" jsonschema:"IPTC Media Topic code; the qcode is medtop: plus the code"`
	Label string   `json:"label"`
	Path  []string `json:"path" jsonschema:"labels from the top-level topic down to this one"`
	Score float32  `json:"score" jsonschema:"cosine similarity, higher is closer"`
}

type namedEntityOut struct {
	ID          uint64         `json:"id" jsonschema:"pass to get_entity, update_entity, delete_entity or merge_entities"`
	Name        string         `json:"name"`
	Type        string         `json:"type" jsonschema:"PERSON, ORG, LOCATION, EVENT or MISC"`
	Title       string         `json:"title,omitempty" jsonschema:"role or position"`
	Description string         `json:"description,omitempty"`
	Aliases     []string       `json:"aliases,omitempty"`
	Meta        map[string]any `json:"meta,omitempty"`
	Articles    int            `json:"articles" jsonschema:"saved articles that mention it (in a story: of the story's)"`
	Mentions    int            `json:"mentions"`
	FirstSeen   string         `json:"first_seen,omitempty" jsonschema:"RFC 3339"`
	LastSeen    string         `json:"last_seen,omitempty" jsonschema:"RFC 3339"`
	Server      string         `json:"server,omitempty"`
	Review      []string       `json:"review,omitempty" jsonschema:"why it may be wrong: two_types (the name is also saved under another type), misc, short_person (one word), one_article"`
}

type storyArticleOut struct {
	URL   string `json:"url"`
	Site  string `json:"site"`
	Title string `json:"title"`
}

type storyOut struct {
	ID          uint64            `json:"id" jsonschema:"pass to get_story with server"`
	Server      string            `json:"server,omitempty"`
	Title       string            `json:"title"`
	Body        string            `json:"body,omitempty" jsonschema:"AI-written summary of the sources, if written yet"`
	Flagged     bool              `json:"flagged,omitempty" jsonschema:"the summary names or numbers something no source contains; check unsupported"`
	Unsupported []string          `json:"unsupported,omitempty"`
	Sources     int               `json:"sources" jsonschema:"articles in the story"`
	Sites       int               `json:"sites"`
	Languages   int               `json:"languages"`
	Words       int               `json:"words"`
	Matches     int               `json:"matches" jsonschema:"watch matches over its articles"`
	Rate        float64           `json:"rate" jsonschema:"articles per hour from first to last seen"`
	FirstSeen   string            `json:"first_seen,omitempty" jsonschema:"RFC 3339"`
	LastSeen    string            `json:"last_seen,omitempty" jsonschema:"RFC 3339"`
	Topics      []storyTopicOut   `json:"topics,omitempty"`
	Articles    []storyArticleOut `json:"articles,omitempty" jsonschema:"only from get_story"`
	Entities    []namedEntityOut  `json:"entities,omitempty" jsonschema:"only from get_story"`
	NextSteps   []string          `json:"next_steps,omitempty" jsonschema:"optional checks you can help with"`
}

type searchStoriesOut struct {
	Stories []storyOut `json:"stories"`
	LeftOut []string   `json:"left_out,omitempty" jsonschema:"servers that did not answer"`
}

type getStoryIn struct {
	ID     uint64 `json:"id" jsonschema:"the story id from search_stories"`
	Server string `json:"server,omitempty" jsonschema:"the server search_stories gave; default: the current one"`
}

type findEntitiesIn struct {
	Search string `json:"search,omitempty" jsonschema:"part of the name or an alias, case ignored (TYPE:part narrows the type); empty for the most mentioned"`
	Type   string `json:"type,omitempty" jsonschema:"PERSON, ORG, LOCATION, EVENT or MISC"`
	Since  string `json:"since,omitempty" jsonschema:"without search: count mentions in articles saved on or after YYYY-MM-DD (default: a week ago)"`
	Server string `json:"server,omitempty" jsonschema:"one server's name from list_servers; default: every server"`
	Limit  int    `json:"limit,omitempty" jsonschema:"maximum results (default 20)"`
	Review bool   `json:"review,omitempty" jsonschema:"instead, the entities most worth checking by hand (with review reasons), most mentioned first"`
}

type findEntitiesOut struct {
	Entities  []namedEntityOut `json:"entities"`
	LeftOut   []string         `json:"left_out,omitempty"`
	NextSteps []string         `json:"next_steps,omitempty" jsonschema:"optional checks you can help with"`
}

func topicOut(code string, score float32) storyTopicOut {
	out := storyTopicOut{Code: code, Score: score, Path: []string{}}
	for _, p := range iptc.Path(code) {
		out.Path = append(out.Path, p.Label["en"])
	}
	if n := len(out.Path); n > 0 {
		out.Label = out.Path[n-1]
	}
	return out
}

func storeStoryOut(st *store.Story, topics []store.StoryTopic) storyOut {
	out := storyOut{ID: uint64(st.ID), Title: st.Title, Body: st.Body, Flagged: st.Flagged, Unsupported: st.Unsupported,
		Sources: st.Sources, Sites: st.Sites, Languages: st.Languages, Words: st.Words, Matches: st.Matches, Rate: st.Rate,
		FirstSeen: rfc3339(st.FirstSeen), LastSeen: rfc3339(st.LastSeen)}
	for _, t := range topics {
		out.Topics = append(out.Topics, topicOut(t.Code, t.Score))
	}
	return out
}

func storeEntityOut(e *store.Entity) namedEntityOut {
	return namedEntityOut{ID: uint64(e.ID), Name: e.Name, Type: e.Type, Title: e.Title, Description: e.Description, Aliases: e.Aliases,
		Meta: e.Meta, Articles: e.Articles, Mentions: e.Mentions, FirstSeen: rfc3339(e.FirstSeen.Time), LastSeen: rfc3339(e.LastSeen.Time)}
}

func clientStoryOut(s *client.Story, server string) storyOut {
	out := storyOut{ID: s.ID, Server: server, Title: s.Title, Body: s.Body, Flagged: s.Flagged, Unsupported: s.Unsupported,
		Sources: s.Sources, Sites: s.Sites, Languages: s.Languages, Words: s.Words, Matches: s.Matches, Rate: s.Rate,
		FirstSeen: rfc3339(s.FirstSeen), LastSeen: rfc3339(s.LastSeen)}
	for _, t := range s.Topics {
		out.Topics = append(out.Topics, storyTopicOut{Code: t.Code, Label: t.Label, Path: t.Path, Score: t.Score})
	}
	for _, a := range s.Articles {
		out.Articles = append(out.Articles, storyArticleOut{URL: a.URL, Site: a.Site, Title: a.Title})
	}
	for _, e := range s.Entities {
		out.Entities = append(out.Entities, clientEntityOut(&e, ""))
	}
	return out
}

func clientEntityOut(e *client.NamedEntity, server string) namedEntityOut {
	return namedEntityOut{ID: e.ID, Name: e.Name, Type: e.Type, Title: e.Title, Description: e.Description, Aliases: e.Aliases,
		Meta: e.Meta, Articles: e.Articles, Mentions: e.Mentions, FirstSeen: rfc3339(e.FirstSeen), LastSeen: rfc3339(e.LastSeen),
		Server: server, Review: e.Review}
}

func entityTypeOK(t string) (string, error) {
	switch u := strings.ToUpper(t); u {
	case "", "PERSON", "ORG", "LOCATION", "EVENT", "MISC":
		return u, nil
	}
	return "", fmt.Errorf("type %q: want PERSON, ORG, LOCATION, EVENT or MISC", t)
}

// eachServer calls f with each server named (all when name is "" or "*"),
// collecting the names of those that fail.
func (t *mcpTools) eachServer(name string, f func(name string, c *client.Client) error) (leftOut []string, err error) {
	var names []string
	if name == "" || name == "*" {
		for _, s := range t.pool.Servers() {
			names = append(names, s.Name)
		}
	} else {
		names = []string{name}
	}
	for _, n := range names {
		c, err := t.pool.Client(n)
		if err == nil {
			err = f(n, c)
		}
		if err != nil {
			if len(names) == 1 {
				return nil, err
			}
			leftOut = append(leftOut, fmt.Sprintf("%s: %v", n, err))
		}
	}
	if len(leftOut) == len(names) && len(names) > 0 {
		return nil, fmt.Errorf("no server answered: %v", leftOut)
	}
	return leftOut, nil
}

func (t *mcpTools) searchStories(ctx context.Context, in searchStoriesIn) (searchStoriesOut, error) {
	since, err := parseDay(in.Since)
	if err != nil {
		return searchStoriesOut{}, err
	}
	switch in.Order {
	case "", "recent", "sources", "rate", "sites":
	default:
		return searchStoriesOut{}, fmt.Errorf("order %q: want recent, sources, rate or sites", in.Order)
	}
	if in.Topic != "" {
		if _, ok := iptc.Get(in.Topic); !ok {
			return searchStoriesOut{}, fmt.Errorf("topic %q is not an IPTC Media Topic code", in.Topic)
		}
	}
	n := searchLimit(in.Limit)
	out := searchStoriesOut{Stories: []storyOut{}}
	if t.store != nil {
		q := store.StoryQuery{Search: in.Search, Entity: in.Entity, Watch: in.Watch, Since: since,
			MinSources: in.MinSources, MinSites: in.MinSites, Order: in.Order, Limit: n}
		if in.Topic != "" {
			q.TopicCodes = topicTree(in.Topic)
		}
		list, err := t.store.FindStories(q)
		if err != nil {
			return out, err
		}
		ids := make([]uint, len(list))
		for i := range list {
			ids[i] = list[i].ID
		}
		topics, err := t.store.StoryTopicsFor(ids)
		if err != nil {
			return out, err
		}
		for i := range list {
			out.Stories = append(out.Stories, storeStoryOut(&list[i], topics[list[i].ID]))
		}
		return out, nil
	}
	out.LeftOut, err = t.eachServer(in.Server, func(name string, c *client.Client) error {
		page, err := c.Stories(ctx, client.StoryOptions{Search: in.Search, Entity: in.Entity, Topic: in.Topic, Watch: in.Watch,
			Since: since, MinSources: in.MinSources, MinSites: in.MinSites, Order: in.Order, PageSize: n})
		if err != nil {
			return err
		}
		for i := range page.Stories {
			out.Stories = append(out.Stories, clientStoryOut(&page.Stories[i], name))
		}
		return nil
	})
	if err != nil {
		return searchStoriesOut{}, err
	}
	// One list across servers, in the order asked for.
	key := func(s storyOut) float64 {
		switch in.Order {
		case "sources":
			return float64(s.Sources)
		case "rate":
			return s.Rate
		case "sites":
			return float64(s.Sites)
		}
		ts, _ := time.Parse(time.RFC3339, s.LastSeen)
		return float64(ts.Unix())
	}
	slices.SortStableFunc(out.Stories, func(a, b storyOut) int {
		ka, kb := key(a), key(b)
		switch {
		case ka > kb:
			return -1
		case ka < kb:
			return 1
		}
		return strings.Compare(b.LastSeen, a.LastSeen)
	})
	if len(out.Stories) > n {
		out.Stories = out.Stories[:n]
	}
	return out, nil
}

// topicTree is code and every IPTC topic under it.
func topicTree(code string) []string {
	out := []string{code}
	for _, t := range iptc.Topics() {
		if t.Code == code {
			continue
		}
		for _, p := range iptc.Path(t.Code) {
			if p.Code == code {
				out = append(out, t.Code)
				break
			}
		}
	}
	return out
}

func (t *mcpTools) getStory(ctx context.Context, in getStoryIn) (*storyOut, error) {
	if in.ID == 0 {
		return nil, errors.New("give id")
	}
	if t.store != nil {
		id := uint(in.ID)
		st, err := t.store.GetStory(id)
		if err != nil {
			return nil, err
		}
		topics, err := t.store.StoryTopics(id)
		if err != nil {
			return nil, err
		}
		out := storeStoryOut(st, topics)
		srcs, err := t.store.StorySources(id)
		if err != nil {
			return nil, err
		}
		for _, a := range srcs {
			out.Articles = append(out.Articles, storyArticleOut{URL: a.URL, Site: a.Site, Title: a.Title})
		}
		ents, err := t.store.StoryEntities(id, 20)
		if err != nil {
			return nil, err
		}
		out.Entities, err = t.storeEntitiesOut(ents)
		if err != nil {
			return nil, err
		}
		out.NextSteps = storyNextSteps(&out)
		return &out, nil
	}
	c, err := t.pool.Client(in.Server)
	if err != nil {
		return nil, err
	}
	s, err := c.Story(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	name := in.Server
	if name == "" {
		name = t.pool.Current().Name
	}
	out := clientStoryOut(s, name)
	out.NextSteps = storyNextSteps(&out)
	return &out, nil
}

func (t *mcpTools) findEntities(ctx context.Context, in findEntitiesIn) (findEntitiesOut, error) {
	typ, err := entityTypeOK(in.Type)
	if err != nil {
		return findEntitiesOut{}, err
	}
	since, err := parseDay(in.Since)
	if err != nil {
		return findEntitiesOut{}, err
	}
	n := searchLimit(in.Limit)
	out := findEntitiesOut{Entities: []namedEntityOut{}}
	if t.store != nil {
		var list []store.Entity
		if in.Review {
			list, err = t.store.EntitiesToReview(typ, n)
		} else if in.Search != "" {
			q := in.Search
			if typ != "" && !strings.Contains(q, ":") {
				q = typ + ":" + q
			}
			list, err = t.store.FindEntities(q, n)
		} else {
			if since.IsZero() {
				since = time.Now().AddDate(0, 0, -7)
			}
			list, err = t.store.TopEntities(typ, since, n)
		}
		if err != nil {
			return out, err
		}
		if out.Entities, err = t.storeEntitiesOut(list); err != nil {
			return out, err
		}
		out.NextSteps = entityNextSteps(out.Entities)
		return out, nil
	}
	out.LeftOut, err = t.eachServer(in.Server, func(name string, c *client.Client) error {
		var list []client.NamedEntity
		var err error
		if in.Review {
			list, err = c.EntitiesToReview(ctx, typ, n)
		} else {
			list, err = c.Entities(ctx, in.Search, typ, since, n)
		}
		if err != nil {
			return err
		}
		for i := range list {
			out.Entities = append(out.Entities, clientEntityOut(&list[i], name))
		}
		return nil
	})
	if err != nil {
		return findEntitiesOut{}, err
	}
	slices.SortStableFunc(out.Entities, func(a, b namedEntityOut) int { return b.Articles - a.Articles })
	if len(out.Entities) > n {
		out.Entities = out.Entities[:n]
	}
	out.NextSteps = entityNextSteps(out.Entities)
	return out, nil
}

// storeEntitiesOut is ents with their review reasons.
func (t *mcpTools) storeEntitiesOut(ents []store.Entity) ([]namedEntityOut, error) {
	why, err := t.store.ReviewReasons(ents)
	if err != nil {
		return nil, err
	}
	out := make([]namedEntityOut, len(ents))
	for i := range ents {
		out[i] = storeEntityOut(&ents[i])
		out[i].Review = why[ents[i].ID]
	}
	return out, nil
}

// entityNextSteps suggests, when some entities may be wrong, how an agent
// can correct them. It is an offer, never required.
func entityNextSteps(ents []namedEntityOut) []string {
	n := 0
	for _, e := range ents {
		if len(e.Review) > 0 && !slices.Equal(e.Review, []string{store.ReviewOneArticle}) {
			n++
		}
	}
	if n == 0 {
		return nil
	}
	return []string{fmt.Sprintf("Optional: %d of these may be wrong (see review). If you can tell, fix the type or name with "+
		"update_entity, fold a duplicate into the full name with merge_entities, or remove a non-entity with "+
		"delete_entity; update_entity with only meta confirms one as right. The review_entities prompt "+
		"walks through a batch.", n)}
}

// storyNextSteps suggests checks on a story an agent can help with.
func storyNextSteps(s *storyOut) []string {
	var out []string
	if s.Flagged {
		out = append(out, "Optional: the summary names or numbers something no source has (see unsupported). Check it "+
			"against the articles; fix it with update_story body, or clear the flag with update_story flagged false.")
	}
	out = append(out, entityNextSteps(s.Entities)...)
	if len(s.Articles) > 1 {
		out = append(out, "Optional: if these articles are not about one event, or the title does not fit them, "+
			"set update_story flagged true or give it a better title (review_stories walks through the newest).")
	}
	return out
}

// addStoryTools adds the tools that read stories and named entities.
func (t *mcpTools) addStoryTools(srv *mcp.Server) {
	servers := t.store == nil
	mcp.AddTool(srv, &mcp.Tool{
		Name:  "search_stories",
		Title: "Search stories",
		Description: "Search stories: groups of saved articles about the same event, each with its metrics " +
			"(articles, sites, growth rate), IPTC topics and, once written, an AI summary of its sources. " +
			"Filter by words, a named entity, a topic or a watch. Use get_story for one story's articles and entities.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: ptr(false)},
		InputSchema: schemaFor[searchStoriesIn](func(p map[string]*jsonschema.Schema) {
			p["since"].Format = "date"
			p["limit"].Minimum, p["limit"].Maximum = minimum(0), ptr(500.0)
			p["min_sources"].Minimum, p["min_sites"].Minimum = minimum(0), minimum(0)
			p["order"].Enum = []any{"recent", "sources", "rate", "sites"}
			p["topic"].Pattern = `^[0-9]{8}$`
			if !servers {
				delete(p, "server")
			}
		}),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in searchStoriesIn) (*mcp.CallToolResult, searchStoriesOut, error) {
		out, err := t.searchStories(ctx, in)
		return nil, out, err
	})
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "get_story",
		Title:       "Get a story",
		Description: "Return one story with its source articles (URLs, sites, titles), topics and the named entities its articles mention most.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: ptr(false)},
		InputSchema: schemaFor[getStoryIn](func(p map[string]*jsonschema.Schema) {
			p["id"].Minimum = minimum(1)
			if !servers {
				delete(p, "server")
			}
		}),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in getStoryIn) (*mcp.CallToolResult, *storyOut, error) {
		out, err := t.getStory(ctx, in)
		return nil, out, err
	})
	mcp.AddTool(srv, &mcp.Tool{
		Name:  "find_entities",
		Title: "Find named entities",
		Description: "Find the named entities (people, organisations, places) saved articles mention, by part of a name " +
			"or alias, or the most mentioned recently. Pass an entity's name, or TYPE:name, as entity to " +
			"search_saved_articles or search_stories to read what mentions it.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: ptr(false)},
		InputSchema: schemaFor[findEntitiesIn](func(p map[string]*jsonschema.Schema) {
			p["since"].Format = "date"
			p["limit"].Minimum, p["limit"].Maximum = minimum(0), ptr(500.0)
			p["type"].Enum = []any{"PERSON", "ORG", "LOCATION", "EVENT", "MISC"}
			if !servers {
				delete(p, "server")
			}
		}),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in findEntitiesIn) (*mcp.CallToolResult, findEntitiesOut, error) {
		out, err := t.findEntities(ctx, in)
		return nil, out, err
	})
}
