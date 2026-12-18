// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/rangertaha/newspaper/client"
	"github.com/rangertaha/newspaper/store"
)

type entityIDIn struct {
	ID     uint64 `json:"id" jsonschema:"the entity id from find_entities or get_story"`
	Server string `json:"server,omitempty" jsonschema:"the server the id came from; default: the current one"`
}

type entitiesToReviewIn struct {
	Type   string `json:"type,omitempty" jsonschema:"PERSON, ORG, LOCATION, EVENT or MISC"`
	Limit  int    `json:"limit,omitempty" jsonschema:"maximum results (default 20)"`
	Server string `json:"server,omitempty" jsonschema:"one server's name from list_servers; default: every server"`
}

type updateEntityIn struct {
	ID            uint64         `json:"id" jsonschema:"the entity id from find_entities or get_story"`
	Name          *string        `json:"name,omitempty" jsonschema:"new display name; the old one stays an alias"`
	Type          *string        `json:"type,omitempty" jsonschema:"PERSON, ORG, LOCATION, EVENT or MISC"`
	Title         *string        `json:"title,omitempty" jsonschema:"role or position, e.g. Senate majority leader; empty clears it"`
	Description   *string        `json:"description,omitempty" jsonschema:"one line; empty clears it"`
	AddAliases    []string       `json:"add_aliases,omitempty" jsonschema:"other names it goes by; later articles that use them link to it"`
	RemoveAliases []string       `json:"remove_aliases,omitempty"`
	Meta          map[string]any `json:"meta,omitempty" jsonschema:"keys to set, e.g. {\"wikidata\": \"Q1340034\"}; a null value removes a key"`
	Server        string         `json:"server,omitempty" jsonschema:"the server the id came from; default: the current one"`
}

type mergeEntitiesIn struct {
	KeepID uint64 `json:"keep_id" jsonschema:"the entity that stays"`
	DropID uint64 `json:"drop_id" jsonschema:"the duplicate: its mentions, names and aliases move to keep_id and it is deleted"`
	Server string `json:"server,omitempty" jsonschema:"the server the ids came from; default: the current one"`
}

type updateStoryIn struct {
	ID      uint64  `json:"id" jsonschema:"the story id from search_stories"`
	Title   *string `json:"title,omitempty"`
	Body    *string `json:"body,omitempty" jsonschema:"a summary written by hand; it replaces the AI-written one and clears its flag"`
	Flagged *bool   `json:"flagged,omitempty" jsonschema:"false once the summary has been checked"`
	Server  string  `json:"server,omitempty" jsonschema:"the server the id came from; default: the current one"`
}

type storyIDIn struct {
	ID     uint64 `json:"id" jsonschema:"the story id from search_stories"`
	Server string `json:"server,omitempty" jsonschema:"the server the id came from; default: the current one"`
}

type updateArticleIn struct {
	URL     string `json:"url" jsonschema:"the saved article's URL"`
	Read    *bool  `json:"read,omitempty"`
	Starred *bool  `json:"starred,omitempty"`
	Server  string `json:"server,omitempty" jsonschema:"the server it is saved on; default: the current one"`
}

type articleFlagsOut struct {
	URL     string `json:"url"`
	Title   string `json:"title"`
	Read    bool   `json:"read"`
	Starred bool   `json:"starred"`
}

type articleURLIn struct {
	URL    string `json:"url" jsonschema:"the saved article's URL"`
	Server string `json:"server,omitempty" jsonschema:"the server it is saved on; default: the current one"`
}

type deletedOut struct {
	Deleted bool `json:"deleted"`
}

type siteOut struct {
	Site     string `json:"site"`
	Articles int64  `json:"articles" jsonschema:"saved articles"`
	Unread   int64  `json:"unread"`
	Latest   string `json:"latest,omitempty" jsonschema:"newest publish or save time, RFC 3339"`
}

type listSitesOut struct {
	Sites []siteOut `json:"sites"`
}

type listRunsIn struct {
	Job    string `json:"job,omitempty" jsonschema:"one job's runs (see list_jobs); default: every job"`
	Limit  int    `json:"limit,omitempty" jsonschema:"maximum results (default 20)"`
	Server string `json:"server,omitempty" jsonschema:"one server's name from list_servers; default: the current one"`
}

type listRunsOut struct {
	Runs []runOut `json:"runs"`
}

type listFailuresIn struct {
	Limit  int    `json:"limit,omitempty" jsonschema:"maximum results (default 100)"`
	Server string `json:"server,omitempty" jsonschema:"one server's name from list_servers; default: the current one"`
}

type failureOut struct {
	URL         string `json:"url"`
	Host        string `json:"host"`
	Job         string `json:"job"`
	Attempts    int    `json:"attempts"`
	Cause       string `json:"cause" jsonschema:"timeout, http_503, blocked, not_article, …"`
	LastError   string `json:"last_error,omitempty"`
	NextAttempt string `json:"next_attempt,omitempty" jsonschema:"RFC 3339"`
	GaveUp      bool   `json:"gave_up" jsonschema:"never retried"`
}

type listFailuresOut struct {
	Failures []failureOut `json:"failures"`
}

// remote is the client for server name when the tools act on servers, nil
// when they act on the service's own database.
func (t *mcpTools) remote(name string) (*client.Client, error) {
	if t.store != nil {
		return nil, nil
	}
	c, _, err := t.server(name)
	return c, err
}

func needID(ids ...uint64) error {
	for _, id := range ids {
		if id == 0 {
			return errors.New("give the id (see find_entities, search_stories)")
		}
	}
	return nil
}

func (t *mcpTools) getEntity(ctx context.Context, in entityIDIn) (*namedEntityOut, error) {
	if err := needID(in.ID); err != nil {
		return nil, err
	}
	c, err := t.remote(in.Server)
	if err != nil {
		return nil, err
	}
	if c == nil {
		e, err := t.store.GetEntity(uint(in.ID))
		if err != nil {
			return nil, err
		}
		out := storeEntityOut(e)
		return &out, nil
	}
	e, err := c.Entity(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	out := clientEntityOut(e, in.Server)
	return &out, nil
}

func (t *mcpTools) updateEntity(ctx context.Context, in updateEntityIn) (*namedEntityOut, error) {
	if err := needID(in.ID); err != nil {
		return nil, err
	}
	if in.Type != nil {
		typ, err := entityTypeOK(*in.Type)
		if err != nil || typ == "" {
			return nil, errors.New("type: want PERSON, ORG, LOCATION, EVENT or MISC")
		}
		in.Type = &typ
	}
	c, err := t.remote(in.Server)
	if err != nil {
		return nil, err
	}
	if c == nil {
		e, err := t.store.UpdateEntity(uint(in.ID), store.EntityEdit{Name: in.Name, Type: in.Type, Title: in.Title,
			Description: in.Description, AddAliases: in.AddAliases, RemoveAliases: in.RemoveAliases, Meta: in.Meta})
		if err != nil {
			return nil, err
		}
		out := storeEntityOut(e)
		return &out, nil
	}
	e, err := c.UpdateEntity(ctx, in.ID, client.EntityEdit{Name: in.Name, Type: in.Type, Title: in.Title,
		Description: in.Description, AddAliases: in.AddAliases, RemoveAliases: in.RemoveAliases, Meta: in.Meta})
	if err != nil {
		return nil, err
	}
	out := clientEntityOut(e, in.Server)
	return &out, nil
}

func (t *mcpTools) deleteEntity(ctx context.Context, in entityIDIn) (deletedOut, error) {
	if err := needID(in.ID); err != nil {
		return deletedOut{}, err
	}
	c, err := t.remote(in.Server)
	if err != nil {
		return deletedOut{}, err
	}
	if c == nil {
		err = t.store.DeleteEntity(uint(in.ID))
	} else {
		err = c.DeleteEntity(ctx, in.ID)
	}
	return deletedOut{Deleted: err == nil}, err
}

func (t *mcpTools) mergeEntities(ctx context.Context, in mergeEntitiesIn) (*namedEntityOut, error) {
	if err := needID(in.KeepID, in.DropID); err != nil {
		return nil, err
	}
	if in.KeepID == in.DropID {
		return nil, errors.New("keep_id and drop_id are the same entity")
	}
	c, err := t.remote(in.Server)
	if err != nil {
		return nil, err
	}
	if c == nil {
		for _, id := range []uint64{in.KeepID, in.DropID} {
			if _, err := t.store.GetEntity(uint(id)); err != nil {
				return nil, err
			}
		}
		if err := t.store.MergeEntities(uint(in.KeepID), uint(in.DropID)); err != nil {
			return nil, err
		}
		e, err := t.store.GetEntity(uint(in.KeepID))
		if err != nil {
			return nil, err
		}
		out := storeEntityOut(e)
		return &out, nil
	}
	e, err := c.MergeEntities(ctx, in.KeepID, in.DropID)
	if err != nil {
		return nil, err
	}
	out := clientEntityOut(e, in.Server)
	return &out, nil
}

func (t *mcpTools) updateStory(ctx context.Context, in updateStoryIn) (*storyOut, error) {
	if err := needID(in.ID); err != nil {
		return nil, err
	}
	c, err := t.remote(in.Server)
	if err != nil {
		return nil, err
	}
	if c == nil {
		st, err := t.store.UpdateStory(uint(in.ID), store.StoryEdit{Title: in.Title, Body: in.Body, Flagged: in.Flagged})
		if err != nil {
			return nil, err
		}
		topics, err := t.store.StoryTopics(st.ID)
		if err != nil {
			return nil, err
		}
		out := storeStoryOut(st, topics)
		return &out, nil
	}
	st, err := c.UpdateStory(ctx, in.ID, in.Title, in.Body, in.Flagged)
	if err != nil {
		return nil, err
	}
	out := clientStoryOut(st, in.Server)
	return &out, nil
}

func (t *mcpTools) deleteStory(ctx context.Context, in storyIDIn) (deletedOut, error) {
	if err := needID(in.ID); err != nil {
		return deletedOut{}, err
	}
	c, err := t.remote(in.Server)
	if err != nil {
		return deletedOut{}, err
	}
	if c == nil {
		err = t.store.DeleteStory(uint(in.ID))
	} else {
		err = c.DeleteStory(ctx, in.ID)
	}
	return deletedOut{Deleted: err == nil}, err
}

func (t *mcpTools) updateArticle(ctx context.Context, in updateArticleIn) (*articleFlagsOut, error) {
	if strings.TrimSpace(in.URL) == "" {
		return nil, errors.New("give url")
	}
	c, err := t.remote(in.Server)
	if err != nil {
		return nil, err
	}
	if c == nil {
		a, err := t.store.GetArticle(in.URL)
		if err != nil {
			return nil, err
		}
		if err := t.store.SetFlags(a.ID, in.Read, in.Starred); err != nil {
			return nil, err
		}
		if a, err = t.store.GetArticleByID(a.ID); err != nil {
			return nil, err
		}
		return &articleFlagsOut{URL: a.URL, Title: a.Title, Read: a.Read, Starred: a.Starred}, nil
	}
	a, err := c.ArticleByURL(ctx, in.URL)
	if err != nil {
		return nil, err
	}
	if a, err = c.SetFlags(ctx, a.ID, in.Read, in.Starred); err != nil {
		return nil, err
	}
	return &articleFlagsOut{URL: a.URL, Title: a.Title, Read: a.Read, Starred: a.Starred}, nil
}

func (t *mcpTools) deleteArticle(ctx context.Context, in articleURLIn) (deletedOut, error) {
	if strings.TrimSpace(in.URL) == "" {
		return deletedOut{}, errors.New("give url")
	}
	c, err := t.remote(in.Server)
	if err != nil {
		return deletedOut{}, err
	}
	if c == nil {
		a, err := t.store.GetArticle(in.URL)
		if err != nil {
			return deletedOut{}, err
		}
		ok, err := t.store.DeleteArticleByID(a.ID)
		return deletedOut{Deleted: ok}, err
	}
	a, err := c.ArticleByURL(ctx, in.URL)
	if err != nil {
		return deletedOut{}, err
	}
	err = c.DeleteArticle(ctx, a.ID)
	return deletedOut{Deleted: err == nil}, err
}

func (t *mcpTools) listSites(ctx context.Context, in serverIn) (listSitesOut, error) {
	out := listSitesOut{Sites: []siteOut{}}
	c, err := t.remote(in.Server)
	if err != nil {
		return out, err
	}
	if c == nil {
		list, err := t.store.Sites()
		for _, s := range list {
			out.Sites = append(out.Sites, siteOut{Site: s.Site, Articles: s.Articles, Unread: s.Unread, Latest: rfc3339(s.Latest)})
		}
		return out, err
	}
	list, err := c.Sites(ctx)
	for _, s := range list {
		out.Sites = append(out.Sites, siteOut{Site: s.Site, Articles: s.Articles, Unread: s.Unread, Latest: rfc3339(s.Latest)})
	}
	return out, err
}

func (t *mcpTools) listRuns(ctx context.Context, in listRunsIn) (listRunsOut, error) {
	out := listRunsOut{Runs: []runOut{}}
	n := in.Limit
	if n <= 0 {
		n = 20
	}
	c, err := t.remote(in.Server)
	if err != nil {
		return out, err
	}
	if c == nil {
		list, err := t.store.ListRuns(in.Job, n)
		for _, r := range list {
			ro := runOut{ID: uint64(r.ID), Job: r.Job, Started: rfc3339(r.StartedAt), Found: r.Found, New: r.New,
				Saved: r.Saved, Failed: r.Failed, Skipped: r.Skipped, Error: r.Error}
			if r.FinishedAt != nil {
				ro.Finished = rfc3339(*r.FinishedAt)
			}
			out.Runs = append(out.Runs, ro)
		}
		return out, err
	}
	list, err := c.Runs(ctx, in.Job, n)
	for i := range list {
		out.Runs = append(out.Runs, *fromRun(&list[i]))
	}
	return out, err
}

func (t *mcpTools) listFailures(ctx context.Context, in listFailuresIn) (listFailuresOut, error) {
	out := listFailuresOut{Failures: []failureOut{}}
	n := in.Limit
	if n <= 0 {
		n = 100
	}
	c, err := t.remote(in.Server)
	if err != nil {
		return out, err
	}
	when := func(ts time.Time) string {
		if ts.IsZero() {
			return ""
		}
		return rfc3339(ts)
	}
	if c == nil {
		list, err := t.store.ListFailures(n)
		for _, f := range list {
			out.Failures = append(out.Failures, failureOut{URL: f.URL, Host: f.Host, Job: f.Job, Attempts: f.Attempts,
				Cause: f.Cause, LastError: f.LastError, NextAttempt: when(f.NextAttempt), GaveUp: f.GaveUp})
		}
		return out, err
	}
	list, err := c.Failures(ctx, n)
	for _, f := range list {
		out.Failures = append(out.Failures, failureOut{URL: f.URL, Host: f.Host, Job: f.Job, Attempts: f.Attempts,
			Cause: f.Cause, LastError: f.LastError, NextAttempt: when(f.NextAttempt), GaveUp: f.GaveUp})
	}
	return out, err
}

// addEditTools adds the tools that change or delete saved entities,
// stories and articles, and list sites, runs and failures.
func (t *mcpTools) addEditTools(srv *mcp.Server) {
	servers := t.store == nil
	var names []any
	if servers {
		for _, s := range t.pool.Servers() {
			names = append(names, s.Name)
		}
	}
	server := func(p map[string]*jsonschema.Schema) {
		if !servers {
			delete(p, "server")
		} else if len(names) > 0 {
			p["server"].Enum = names
		}
	}
	closed := ptr(false)
	edit := &mcp.ToolAnnotations{IdempotentHint: true, DestructiveHint: ptr(false), OpenWorldHint: closed}
	destroy := &mcp.ToolAnnotations{DestructiveHint: ptr(true), IdempotentHint: true, OpenWorldHint: closed}
	read := &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: closed}
	types := []any{"PERSON", "ORG", "LOCATION", "EVENT", "MISC"}

	mcp.AddTool(srv, &mcp.Tool{
		Name: "get_entity", Title: "Get a named entity",
		Description: "Return one named entity by id: name, type, role, description, aliases, meta (e.g. its Wikidata id) and counts.",
		Annotations: read,
		InputSchema: schemaFor[entityIDIn](func(p map[string]*jsonschema.Schema) { p["id"].Minimum = minimum(1); server(p) }),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in entityIDIn) (*mcp.CallToolResult, *namedEntityOut, error) {
		out, err := t.getEntity(ctx, in)
		return nil, out, err
	})
	mcp.AddTool(srv, &mcp.Tool{
		Name: "entities_to_review", Title: "Entities to check",
		Description: "List the named entities most likely to be wrong (a name saved under two types, MISC, one-word " +
			"people), not yet checked, most mentioned first, each with its review reasons. The same as find_entities " +
			"with review true. Fixing them is optional: update_entity, merge_entities or delete_entity.",
		Annotations: read,
		InputSchema: schemaFor[entitiesToReviewIn](func(p map[string]*jsonschema.Schema) {
			p["limit"].Minimum, p["limit"].Maximum = minimum(0), ptr(500.0)
			p["type"].Enum = types
			server(p)
		}),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in entitiesToReviewIn) (*mcp.CallToolResult, findEntitiesOut, error) {
		out, err := t.findEntities(ctx, findEntitiesIn{Review: true, Type: in.Type, Limit: in.Limit, Server: in.Server})
		return nil, out, err
	})
	mcp.AddTool(srv, &mcp.Tool{
		Name: "update_entity", Title: "Correct a named entity",
		Description: "Correct a named entity: its name, type, role, description, aliases or meta. Fields left out stay as " +
			"they are. A new name keeps the old one as an alias; aliases added link later articles that use them. " +
			"If another entity already has the new name and type, merge the two with merge_entities instead.",
		Annotations: edit,
		InputSchema: schemaFor[updateEntityIn](func(p map[string]*jsonschema.Schema) {
			p["id"].Minimum = minimum(1)
			p["type"].Enum = append(types, nil)
			server(p)
		}),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in updateEntityIn) (*mcp.CallToolResult, *namedEntityOut, error) {
		out, err := t.updateEntity(ctx, in)
		return nil, out, err
	})
	mcp.AddTool(srv, &mcp.Tool{
		Name: "delete_entity", Title: "Delete a named entity",
		Description: "Delete a named entity that is not one (a misread phrase, a site's name taken for a person) and its " +
			"links to articles. The articles stay. A later article can create it again.",
		Annotations: destroy,
		InputSchema: schemaFor[entityIDIn](func(p map[string]*jsonschema.Schema) { p["id"].Minimum = minimum(1); server(p) }),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in entityIDIn) (*mcp.CallToolResult, deletedOut, error) {
		out, err := t.deleteEntity(ctx, in)
		return nil, out, err
	})
	mcp.AddTool(srv, &mcp.Tool{
		Name: "merge_entities", Title: "Merge duplicate entities",
		Description: "Merge two entities that are the same person, organisation or place (e.g. \"Starmer\" into \"Keir Starmer\"): " +
			"drop_id's mentions, names and aliases move to keep_id, and drop_id is deleted. Refused when both have " +
			"different Wikidata ids.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: ptr(true), OpenWorldHint: closed},
		InputSchema: schemaFor[mergeEntitiesIn](func(p map[string]*jsonschema.Schema) {
			p["keep_id"].Minimum, p["drop_id"].Minimum = minimum(1), minimum(1)
			server(p)
		}),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in mergeEntitiesIn) (*mcp.CallToolResult, *namedEntityOut, error) {
		out, err := t.mergeEntities(ctx, in)
		return nil, out, err
	})
	mcp.AddTool(srv, &mcp.Tool{
		Name: "update_story", Title: "Edit a story",
		Description: "Change a story's title or summary, or clear its review flag once its summary has been checked " +
			"against the sources. Fields left out stay as they are.",
		Annotations: edit,
		InputSchema: schemaFor[updateStoryIn](func(p map[string]*jsonschema.Schema) { p["id"].Minimum = minimum(1); server(p) }),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in updateStoryIn) (*mcp.CallToolResult, *storyOut, error) {
		out, err := t.updateStory(ctx, in)
		return nil, out, err
	})
	mcp.AddTool(srv, &mcp.Tool{
		Name: "delete_story", Title: "Delete a story",
		Description: "Delete a story that groups unrelated articles. Its articles stay and can form new stories.",
		Annotations: destroy,
		InputSchema: schemaFor[storyIDIn](func(p map[string]*jsonschema.Schema) { p["id"].Minimum = minimum(1); server(p) }),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in storyIDIn) (*mcp.CallToolResult, deletedOut, error) {
		out, err := t.deleteStory(ctx, in)
		return nil, out, err
	})
	mcp.AddTool(srv, &mcp.Tool{
		Name: "update_article", Title: "Mark a saved article",
		Description: "Mark a saved article read or unread, starred or not. Fields left out stay as they are.",
		Annotations: edit,
		InputSchema: schemaFor[updateArticleIn](func(p map[string]*jsonschema.Schema) { uriFormat(p["url"]); server(p) }),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in updateArticleIn) (*mcp.CallToolResult, *articleFlagsOut, error) {
		out, err := t.updateArticle(ctx, in)
		return nil, out, err
	})
	mcp.AddTool(srv, &mcp.Tool{
		Name: "delete_article", Title: "Delete a saved article",
		Description: "Delete a saved article (one that is not news, or a duplicate) with its text, entity links and topics.",
		Annotations: destroy,
		InputSchema: schemaFor[articleURLIn](func(p map[string]*jsonschema.Schema) { uriFormat(p["url"]); server(p) }),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in articleURLIn) (*mcp.CallToolResult, deletedOut, error) {
		out, err := t.deleteArticle(ctx, in)
		return nil, out, err
	})
	mcp.AddTool(srv, &mcp.Tool{
		Name: "list_sites", Title: "List sites with saved articles",
		Description: "List the sites articles were saved from, with how many, how many unread, and the newest.",
		Annotations: read,
		InputSchema: schemaFor[serverIn](server),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in serverIn) (*mcp.CallToolResult, listSitesOut, error) {
		out, err := t.listSites(ctx, in)
		return nil, out, err
	})
	mcp.AddTool(srv, &mcp.Tool{
		Name: "list_runs", Title: "List job runs",
		Description: "List recent runs of the server's jobs (crawls, feed checks, …), newest first, with what each found and saved.",
		Annotations: read,
		InputSchema: schemaFor[listRunsIn](func(p map[string]*jsonschema.Schema) {
			p["limit"].Minimum, p["limit"].Maximum = minimum(0), ptr(500.0)
			server(p)
		}),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in listRunsIn) (*mcp.CallToolResult, listRunsOut, error) {
		out, err := t.listRuns(ctx, in)
		return nil, out, err
	})
	mcp.AddTool(srv, &mcp.Tool{
		Name: "list_failures", Title: "List failed URLs",
		Description: "List URLs that could not be saved, why, and when they are retried (or given up on).",
		Annotations: read,
		InputSchema: schemaFor[listFailuresIn](func(p map[string]*jsonschema.Schema) {
			p["limit"].Minimum, p["limit"].Maximum = minimum(0), ptr(1000.0)
			server(p)
		}),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in listFailuresIn) (*mcp.CallToolResult, listFailuresOut, error) {
		out, err := t.listFailures(ctx, in)
		return nil, out, err
	})
}
