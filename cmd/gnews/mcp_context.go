// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	newspaper "github.com/rangertaha/gnews"
)

// Resources give an agent articles and reference data as context it can
// attach, and prompts are ready-made tasks that tell it which tools to use.

const (
	articleURIPrefix = "newspaper://article/"
	savedURIPrefix   = "newspaper://saved/"
	languagesURI     = "newspaper://languages"
	savedRecentURI   = "newspaper://saved"
)

func (t *mcpTools) addResources(srv *mcp.Server) {
	srv.AddResource(&mcp.Resource{
		URI:         languagesURI,
		Name:        "languages",
		Title:       "Supported languages",
		Description: "ISO-639-1 codes of the languages extraction and NLP support, as a JSON array.",
		MIMEType:    "application/json",
	}, func(context.Context, *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		return jsonResource(languagesURI, newspaper.Languages())
	})

	srv.AddResourceTemplate(&mcp.ResourceTemplate{
		URITemplate: articleURIPrefix + "{+url}",
		Name:        "article",
		Title:       "News article",
		Description: "Downloads the article at url and returns its title, byline, date, summary and clean body text as Markdown, " +
			"e.g. newspaper://article/https://example.com/story.",
		MIMEType: "text/markdown",
	}, func(_ context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		raw := strings.TrimPrefix(req.Params.URI, articleURIPrefix)
		a, err := t.article(raw, "", articleOpts{MaxChars: -1}, t.cfg.Clone())
		if err != nil {
			return nil, err
		}
		return markdownResource(req.Params.URI, articleMarkdown(a)), nil
	})

	if t.saved == nil {
		return
	}
	srv.AddResource(&mcp.Resource{
		URI:         savedRecentURI,
		Name:        "saved-articles",
		Title:       "Recently saved articles",
		Description: "The 50 newest saved articles (URL, title, site, date, summary, read and starred), as JSON.",
		MIMEType:    "application/json",
	}, func(ctx context.Context, _ *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		out, err := t.saved.search(ctx, searchSavedIn{Limit: 50})
		if err != nil {
			return nil, err
		}
		return jsonResource(savedRecentURI, out)
	})
	srv.AddResourceTemplate(&mcp.ResourceTemplate{
		URITemplate: savedURIPrefix + "{+url}",
		Name:        "saved-article",
		Title:       "Saved article",
		Description: "A saved article as Markdown, without downloading it again, " +
			"e.g. newspaper://saved/https://example.com/story.",
		MIMEType: "text/markdown",
	}, func(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		raw := strings.TrimPrefix(req.Params.URI, savedURIPrefix)
		a, err := t.saved.get(ctx, raw)
		if errors.Is(err, errNotSaved) {
			return nil, mcp.ResourceNotFoundError(req.Params.URI)
		}
		if err != nil {
			return nil, err
		}
		return markdownResource(req.Params.URI, articleMarkdown(a)), nil
	})
}

func jsonResource(uri string, v any) (*mcp.ReadResourceResult, error) {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return nil, err
	}
	return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{URI: uri, MIMEType: "application/json", Text: string(b)}}}, nil
}

func markdownResource(uri, text string) *mcp.ReadResourceResult {
	return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{URI: uri, MIMEType: "text/markdown", Text: text}}}
}

// articleMarkdown renders an article as Markdown for an agent to read.
func articleMarkdown(a *articleOut) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n", a.Title)
	meta := []string{}
	if a.SiteName != "" {
		meta = append(meta, a.SiteName)
	}
	if len(a.Authors) > 0 {
		meta = append(meta, "by "+strings.Join(a.Authors, ", "))
	}
	if a.PublishDate != "" {
		meta = append(meta, a.PublishDate)
	}
	if len(meta) > 0 {
		b.WriteString(strings.Join(meta, " · ") + "\n\n")
	}
	fmt.Fprintf(&b, "Source: <%s>\n\n", a.URL)
	if a.Summary != "" {
		fmt.Fprintf(&b, "## Summary\n\n%s\n\n", a.Summary)
	}
	if len(a.Keywords) > 0 {
		fmt.Fprintf(&b, "Keywords: %s\n\n", strings.Join(a.Keywords, ", "))
	}
	b.WriteString("## Text\n\n")
	b.WriteString(a.Text)
	b.WriteString("\n")
	return b.String()
}

// Prompts.

type promptDef struct {
	prompt  *mcp.Prompt
	handler mcp.PromptHandler
}

func (t *mcpTools) addPrompts(srv *mcp.Server) {
	defs := []promptDef{
		{&mcp.Prompt{
			Name:        "summarize_article",
			Title:       "Summarize an article",
			Description: "Download an article and ask for a summary of it, with the article attached as context.",
			Arguments: []*mcp.PromptArgument{
				{Name: "url", Description: "the article URL", Required: true},
				{Name: "length", Description: "summary length in sentences (default 5)"},
			},
		}, t.summarizePrompt},
		{&mcp.Prompt{
			Name:        "site_digest",
			Title:       "Digest of a news site",
			Description: "What a news site or section is publishing now.",
			Arguments: []*mcp.PromptArgument{
				{Name: "url", Description: "the site's home or section URL", Required: true},
				{Name: "articles", Description: "how many articles to read (default 8, at most 30)"},
			},
		}, textPrompt("Site digest", func(args map[string]string) (string, error) {
			if err := t.checkURL(args["url"]); err != nil {
				return "", err
			}
			n, err := intArg(args, "articles", 8, 1, 30)
			if err != nil {
				return "", err
			}
			return fmt.Sprintf("Make a digest of what %s is publishing.\n\n"+
				"1. Call discover_source with {\"url\": %q, \"only_in_path\": true, \"limit\": 100}.\n"+
				"2. Pick %d article URLs that look like the newest distinct stories and call extract_articles with skip_nlp false.\n"+
				"3. Group the stories by theme. For each story give the headline, date, one-sentence summary and URL.",
				args["url"], args["url"], n), nil
		})},
	}
	if t.saved != nil {
		defs = append(defs, promptDef{&mcp.Prompt{
			Name:        "catch_up",
			Title:       "Catch up on unread articles",
			Description: "Brief the unread saved articles by theme, then mark the ones covered as read.",
			Arguments: []*mcp.PromptArgument{
				{Name: "limit", Description: "how many unread articles to cover (default 20, at most 100)"},
				{Name: "search", Description: "only unread articles with these words"},
			},
		}, textPrompt("Catch up on unread articles", func(args map[string]string) (string, error) {
			n, err := intArg(args, "limit", 20, 1, 100)
			if err != nil {
				return "", err
			}
			q, _ := json.Marshal(map[string]any{"unread_only": true, "limit": n, "search": args["search"]})
			return fmt.Sprintf("Catch me up on my unread saved articles.\n\n"+
				"1. Call search_saved_articles with %s.\n"+
				"2. Call get_saved_article for any whose summary is not enough to brief it.\n"+
				"3. Group the stories by theme; for each give the headline, site, date and one or two sentences, and "+
				"point out where several sites cover the same story.\n"+
				"4. Call review_article with read true for each article you covered, and starred true for any "+
				"I should come back to; say which you starred and why.", q), nil
		})}, promptDef{&mcp.Prompt{
			Name:        "research_saved",
			Title:       "Answer from saved articles",
			Description: "Answer a question using only the saved articles, with citations.",
			Arguments: []*mcp.PromptArgument{
				{Name: "question", Description: "the question to answer", Required: true},
			},
		}, textPrompt("Research saved articles", func(args map[string]string) (string, error) {
			return fmt.Sprintf("Answer this question using only the saved articles: %q.\n\n"+
				"1. Call search_saved_articles with a few different sets of key words from the question.\n"+
				"2. Call get_saved_article for the results that look relevant.\n"+
				"3. Answer with citations (title and URL). If the saved articles do not answer the question, say so "+
				"instead of using outside knowledge.", args["question"]), nil
		})}, promptDef{&mcp.Prompt{
			Name:  "review_entities",
			Title: "Check uncertain named entities",
			Description: "Go through the named entities most likely to be wrong (a name saved under two types, MISC, " +
				"one-word people) and correct those you can tell are wrong. Optional help; skip what you are unsure of.",
			Arguments: []*mcp.PromptArgument{
				{Name: "limit", Description: "how many entities to check (default 20, at most 100)"},
				{Name: "type", Description: "only this type: PERSON, ORG, LOCATION, EVENT or MISC"},
			},
		}, textPrompt("Check uncertain named entities", func(args map[string]string) (string, error) {
			n, err := intArg(args, "limit", 20, 1, 100)
			if err != nil {
				return "", err
			}
			typ, err := entityTypeOK(args["type"])
			if err != nil {
				return "", err
			}
			q, _ := json.Marshal(map[string]any{"review": true, "limit": n, "type": typ})
			return fmt.Sprintf("Help check the named entities the news crawler is least sure of.\n\n"+
				"1. Call find_entities with %s. Each entity's review field says why it may be wrong: two_types "+
				"(the same name is also saved under another type), misc (the type is unknown), short_person "+
				"(one word: often the surname of someone saved in full), one_article.\n"+
				"2. For each, decide only what you can tell from the name, your knowledge and, if needed, the "+
				"articles (search_saved_articles with entity set to its name):\n"+
				"   - wrong type: update_entity with the right type;\n"+
				"   - the same person, organisation or place as another entity (a surname, an acronym, a "+
				"misspelling): find_entities to find the full one, then merge_entities keeping the full name;\n"+
				"   - not an entity at all (a phrase, a heading, a site's name taken for a person): delete_entity;\n"+
				"   - right as it is: update_entity with meta {\"checked_by\": \"agent\"} so it is not asked again;\n"+
				"   - you can add title, description or meta.wikidata when you know them for sure.\n"+
				"3. Skip any you are unsure of. End with a short list of what you changed and why.", q), nil
		})}, promptDef{&mcp.Prompt{
			Name:  "review_stories",
			Title: "Check the newest stories",
			Description: "Check that each of the newest stories groups articles about one event and has a fitting title, " +
				"and flag or fix those that do not. Optional help.",
			Arguments: []*mcp.PromptArgument{
				{Name: "limit", Description: "how many stories to check (default 10, at most 50)"},
			},
		}, textPrompt("Check the newest stories", func(args map[string]string) (string, error) {
			n, err := intArg(args, "limit", 10, 1, 50)
			if err != nil {
				return "", err
			}
			q, _ := json.Marshal(map[string]any{"order": "recent", "min_sources": 2, "limit": n})
			return fmt.Sprintf("Help check the stories the news crawler grouped most recently.\n\n"+
				"1. Call search_stories with %s.\n"+
				"2. For each, call get_story and read its articles' titles (get_saved_article when titles are not enough).\n"+
				"3. If the articles are about different events, call update_story with flagged true. If the title "+
				"does not describe the event, call update_story with a short factual title. If the summary states "+
				"something no article supports, fix it with update_story body.\n"+
				"4. Skip any you are unsure of. End with a short list of what you changed and why.", q), nil
		})})
	}
	for _, d := range defs {
		srv.AddPrompt(d.prompt, requireArgs(d.prompt, d.handler))
	}
}

// summarizePrompt attaches the article itself, so the agent can answer
// without a tool call.
func (t *mcpTools) summarizePrompt(_ context.Context, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
	args := req.Params.Arguments
	n, err := intArg(args, "length", 5, 1, 30)
	if err != nil {
		return nil, err
	}
	a, err := t.article(args["url"], "", articleOpts{MaxChars: -1}, t.cfg.Clone())
	if err != nil {
		return nil, fmt.Errorf("%s: %w", args["url"], err)
	}
	return &mcp.GetPromptResult{
		Description: "Summarize " + a.Title,
		Messages: []*mcp.PromptMessage{
			{Role: "user", Content: &mcp.EmbeddedResource{Resource: &mcp.ResourceContents{
				URI: articleURIPrefix + a.URL, MIMEType: "text/markdown", Text: articleMarkdown(a),
			}}},
			{Role: "user", Content: &mcp.TextContent{Text: fmt.Sprintf(
				"Summarize the attached article in %d sentences. Keep names, numbers and dates exact, "+
					"and say who is quoted. End with the article's title, publisher and URL.", n)}},
		},
	}, nil
}

func textPrompt(desc string, build func(map[string]string) (string, error)) mcp.PromptHandler {
	return func(_ context.Context, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
		text, err := build(req.Params.Arguments)
		if err != nil {
			return nil, err
		}
		return &mcp.GetPromptResult{
			Description: desc,
			Messages:    []*mcp.PromptMessage{{Role: "user", Content: &mcp.TextContent{Text: text}}},
		}, nil
	}
}

// requireArgs rejects a prompt request that lacks a required argument.
func requireArgs(p *mcp.Prompt, h mcp.PromptHandler) mcp.PromptHandler {
	return func(ctx context.Context, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
		for _, a := range p.Arguments {
			if a.Required && strings.TrimSpace(req.Params.Arguments[a.Name]) == "" {
				return nil, fmt.Errorf("prompt %s: argument %q is required", p.Name, a.Name)
			}
		}
		return h(ctx, req)
	}
}

func intArg(args map[string]string, name string, def, lo, hi int) (int, error) {
	v := strings.TrimSpace(args[name])
	if v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < lo || n > hi {
		return 0, fmt.Errorf("argument %q: want a whole number from %d to %d", name, lo, hi)
	}
	return n, nil
}
