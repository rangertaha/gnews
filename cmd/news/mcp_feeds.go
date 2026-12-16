// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"errors"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/rangertaha/newspaper/client"
)

type feedOut struct {
	ID        int64  `json:"id"`
	URL       string `json:"url"`
	Domain    string `json:"domain"`
	Title     string `json:"title,omitempty"`
	Kind      string `json:"kind" jsonschema:"rss, atom, json or sitemap (a news sitemap)"`
	Status    string `json:"status" jsonschema:"active (checked), paused or failed (given up after repeated errors)"`
	Origin    string `json:"origin" jsonschema:"crawl (a crawl found it) or user"`
	Schedule  string `json:"schedule,omitempty" jsonschema:"its own cron schedule; empty when it follows the adaptive one"`
	Interval  string `json:"interval,omitempty" jsonschema:"the adaptive schedule's wait between checks, e.g. 30m0s"`
	NextCheck string `json:"next_check,omitempty"`
	LastCheck string `json:"last_check,omitempty"`
	LastNew   string `json:"last_new,omitempty" jsonschema:"when a check last found a new item"`
	Checks    int    `json:"checks"`
	Items     int    `json:"items" jsonschema:"new items found, all checks"`
	Failures  int    `json:"failures,omitempty" jsonschema:"errors in a row"`
	LastError string `json:"last_error,omitempty"`
}

func rfc3339(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

func fromFeed(f client.Feed) feedOut {
	o := feedOut{ID: f.ID, URL: f.URL, Domain: f.Domain, Title: f.Title, Kind: f.Kind, Status: f.Status, Origin: f.Origin,
		Schedule: f.Schedule, NextCheck: rfc3339(f.NextCheck), LastCheck: rfc3339(f.LastCheck), LastNew: rfc3339(f.LastNew),
		Checks: f.Checks, Items: f.Items, Failures: f.Failures, LastError: f.LastError}
	if f.Interval > 0 {
		o.Interval = f.Interval.String()
	}
	return o
}

type listFeedsIn struct {
	Site   string `json:"site,omitempty" jsonschema:"only this site's feeds, by domain"`
	Status string `json:"status,omitempty" jsonschema:"only feeds with this status"`
	serverIn
}

type listFeedsOut struct {
	Server string    `json:"server"`
	Feeds  []feedOut `json:"feeds"`
}

type addFeedIn struct {
	URL      string `json:"url" jsonschema:"the feed's URL: RSS, Atom, JSON Feed or a news sitemap"`
	Schedule string `json:"schedule,omitempty" jsonschema:"check it on its own cron schedule, e.g. @every 15m; default: adaptive"`
	serverIn
}

type setFeedIn struct {
	Feed     string  `json:"feed" jsonschema:"the feed's URL or id, as list_feeds gives it"`
	Status   string  `json:"status,omitempty" jsonschema:"active to check it, or paused"`
	Schedule *string `json:"schedule,omitempty" jsonschema:"its own cron schedule, e.g. @every 15m; empty string for the adaptive one"`
	serverIn
}

type removeFeedIn struct {
	Feed string `json:"feed" jsonschema:"the feed's URL or id, as list_feeds gives it"`
	serverIn
}

type feedResultOut struct {
	Server string   `json:"server"`
	Feed   *feedOut `json:"feed,omitempty"`
}

type checkFeedsOut struct {
	Server  string `json:"server"`
	Checked int    `json:"checked" jsonschema:"feeds fetched"`
	New     int    `json:"new_items" jsonschema:"new items they listed"`
	Saved   int    `json:"saved" jsonschema:"articles saved from them"`
}

func (t *mcpTools) addFeedTools(srv *mcp.Server, serverSchema func(map[string]*jsonschema.Schema)) {
	feedStatusEnum := []any{client.FeedActive, client.FeedPaused, client.FeedFailed}
	mcp.AddTool(srv, &mcp.Tool{
		Name:  "list_feeds",
		Title: "List a server's feeds",
		Description: "List the feeds (RSS, Atom, JSON Feed and news sitemaps) a server checks for new articles, " +
			"each on its own schedule: those its crawls found and those added by hand.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: ptr(false)},
		InputSchema: schemaFor[listFeedsIn](func(p map[string]*jsonschema.Schema) {
			p["status"].Enum = feedStatusEnum
			serverSchema(p)
		}),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in listFeedsIn) (*mcp.CallToolResult, listFeedsOut, error) {
		c, name, err := t.server(in.Server)
		if err != nil {
			return nil, listFeedsOut{}, err
		}
		feeds, err := c.Feeds(ctx, in.Site, in.Status)
		if err != nil {
			return nil, listFeedsOut{}, err
		}
		out := listFeedsOut{Server: name, Feeds: []feedOut{}}
		for _, f := range feeds {
			out.Feeds = append(out.Feeds, fromFeed(f))
		}
		return nil, out, nil
	})
	mcp.AddTool(srv, &mcp.Tool{
		Name:  "add_feed",
		Title: "Add a feed",
		Description: "Have a server check a feed (RSS, Atom, JSON Feed or a news sitemap) for new articles from now on, " +
			"on its own cron schedule or the adaptive one. The server checks that it is a feed first.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: ptr(false), IdempotentHint: true, OpenWorldHint: ptr(true)},
		InputSchema: schemaFor[addFeedIn](serverSchema),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in addFeedIn) (*mcp.CallToolResult, feedResultOut, error) {
		c, name, err := t.server(in.Server)
		if err != nil {
			return nil, feedResultOut{}, err
		}
		f, err := c.AddFeed(ctx, in.URL, in.Schedule)
		if err != nil {
			return nil, feedResultOut{}, err
		}
		o := fromFeed(*f)
		return nil, feedResultOut{Server: name, Feed: &o}, nil
	})
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "set_feed",
		Title:       "Pause, resume or schedule a feed",
		Description: "Set a feed's status (active to check it, paused to stop for now), its own check schedule, or both.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: ptr(false), IdempotentHint: true, OpenWorldHint: ptr(false)},
		InputSchema: schemaFor[setFeedIn](func(p map[string]*jsonschema.Schema) {
			p["status"].Enum = []any{client.FeedActive, client.FeedPaused}
			serverSchema(p)
		}),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in setFeedIn) (*mcp.CallToolResult, feedResultOut, error) {
		c, name, err := t.server(in.Server)
		if err != nil {
			return nil, feedResultOut{}, err
		}
		if in.Status == "" && in.Schedule == nil {
			return nil, feedResultOut{}, errors.New("give a status, a schedule or both")
		}
		var f *client.Feed
		if in.Schedule != nil {
			if f, err = c.SetFeedSchedule(ctx, in.Feed, *in.Schedule); err != nil {
				return nil, feedResultOut{}, err
			}
		}
		if in.Status != "" {
			if f, err = c.SetFeedStatus(ctx, in.Feed, in.Status); err != nil {
				return nil, feedResultOut{}, err
			}
		}
		o := fromFeed(*f)
		return nil, feedResultOut{Server: name, Feed: &o}, nil
	})
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "check_feeds",
		Title:       "Check due feeds now",
		Description: "Have a server check the feeds that are due now and save their new articles, without waiting for its next round.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: ptr(false), OpenWorldHint: ptr(true)},
		InputSchema: schemaFor[serverIn](serverSchema),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in serverIn) (*mcp.CallToolResult, checkFeedsOut, error) {
		c, name, err := t.server(in.Server)
		if err != nil {
			return nil, checkFeedsOut{}, err
		}
		r, err := c.CheckFeeds(ctx)
		if err != nil {
			return nil, checkFeedsOut{}, err
		}
		return nil, checkFeedsOut{Server: name, Checked: r.Checked, New: r.New, Saved: r.Saved}, nil
	})
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "remove_feed",
		Title:       "Remove a feed",
		Description: "Forget a feed; the articles saved from it stay. A later crawl that finds it saves it again.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: ptr(true), IdempotentHint: true, OpenWorldHint: ptr(false)},
		InputSchema: schemaFor[removeFeedIn](serverSchema),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in removeFeedIn) (*mcp.CallToolResult, feedResultOut, error) {
		c, name, err := t.server(in.Server)
		if err != nil {
			return nil, feedResultOut{}, err
		}
		if err := c.RemoveFeed(ctx, in.Feed); err != nil {
			return nil, feedResultOut{}, err
		}
		return nil, feedResultOut{Server: name}, nil
	})
}
