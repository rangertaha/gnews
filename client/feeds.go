// SPDX-License-Identifier: MIT

package client

import (
	"context"
	"fmt"
	"time"

	pb "github.com/rangertaha/newspaper/api/newspaper/v1"
)

// Feed statuses.
const (
	FeedActive = "active" // checked on its schedule
	FeedPaused = "paused" // kept, not checked
	FeedFailed = "failed" // given up on after repeated errors
)

var feedStatuses = map[string]pb.FeedStatus{
	FeedActive: pb.FeedStatus_FEED_STATUS_ACTIVE,
	FeedPaused: pb.FeedStatus_FEED_STATUS_PAUSED,
	FeedFailed: pb.FeedStatus_FEED_STATUS_FAILED,
}

// Feed is an RSS, Atom or JSON feed, or a news sitemap, that a server
// checks for new articles on its own schedule.
type Feed struct {
	ID     int64
	URL    string
	Domain string // the site, without "www."
	Title  string
	Kind   string // "rss", "atom", "json" or "sitemap"
	Status string // FeedActive, FeedPaused or FeedFailed
	Origin string // "crawl" or "user"
	// Schedule is its own cron schedule; "" when it follows the adaptive
	// one, checked every Interval.
	Schedule  string
	Interval  time.Duration
	NextCheck time.Time
	LastCheck time.Time
	LastNew   time.Time // when a check last found a new item
	Checks    int
	Items     int // new items found, all checks
	Failures  int // errors in a row
	LastError string
}

func fromFeed(f *pb.Feed) Feed {
	out := Feed{ID: f.GetId(), URL: f.GetUrl(), Domain: f.GetDomain(), Title: f.GetTitle(), Kind: f.GetKind(),
		Origin: f.GetOrigin(), Schedule: f.GetSchedule(), Interval: f.GetInterval().AsDuration(),
		NextCheck: toTime(f.GetNextCheckTime()), LastCheck: toTime(f.GetLastCheckTime()), LastNew: toTime(f.GetLastNewTime()),
		Checks: int(f.GetChecks()), Items: int(f.GetItems()), Failures: int(f.GetFailures()), LastError: f.GetLastError()}
	for k, v := range feedStatuses {
		if v == f.GetStatus() {
			out.Status = k
		}
	}
	return out
}

// Feeds returns the server's feeds, of one site and one status when given.
func (c *Client) Feeds(ctx context.Context, domain, status string) ([]Feed, error) {
	in := &pb.ListFeedsRequest{Domain: domain}
	if status != "" {
		st, ok := feedStatuses[status]
		if !ok {
			return nil, fmt.Errorf("%w: unknown status %q", ErrInvalidArgument, status)
		}
		in.Status = st
	}
	r, err := c.rpc.ListFeeds(ctx, in)
	if err != nil {
		return nil, convert(err)
	}
	out := make([]Feed, len(r.GetFeeds()))
	for i, f := range r.GetFeeds() {
		out[i] = fromFeed(f)
	}
	return out, nil
}

// AddFeed adds a feed, on its own cron schedule or ("") the adaptive one.
// The server checks that it is a feed first.
func (c *Client) AddFeed(ctx context.Context, url, schedule string) (*Feed, error) {
	r, err := c.rpc.AddFeed(ctx, &pb.AddFeedRequest{Url: url, Schedule: schedule})
	if err != nil {
		return nil, convert(err)
	}
	f := fromFeed(r.GetFeed())
	return &f, nil
}

// SetFeedStatus pauses (FeedPaused) or resumes (FeedActive) a feed, given
// by its URL or id.
func (c *Client) SetFeedStatus(ctx context.Context, feed, status string) (*Feed, error) {
	if status != FeedActive && status != FeedPaused {
		return nil, fmt.Errorf("%w: status must be active or paused", ErrInvalidArgument)
	}
	r, err := c.rpc.UpdateFeed(ctx, &pb.UpdateFeedRequest{Feed: feed, Status: feedStatuses[status]})
	if err != nil {
		return nil, convert(err)
	}
	f := fromFeed(r.GetFeed())
	return &f, nil
}

// SetFeedSchedule gives a feed its own cron schedule, or with "" puts it
// back on the adaptive one.
func (c *Client) SetFeedSchedule(ctx context.Context, feed, schedule string) (*Feed, error) {
	r, err := c.rpc.UpdateFeed(ctx, &pb.UpdateFeedRequest{Feed: feed, Schedule: &schedule})
	if err != nil {
		return nil, convert(err)
	}
	f := fromFeed(r.GetFeed())
	return &f, nil
}

// RemoveFeed forgets a feed; the articles saved from it stay.
func (c *Client) RemoveFeed(ctx context.Context, feed string) error {
	if _, err := c.rpc.DeleteFeed(ctx, &pb.DeleteFeedRequest{Feed: feed}); err != nil {
		return convert(err)
	}
	return nil
}

// FeedCheck is the outcome of CheckFeeds.
type FeedCheck struct {
	Checked int // feeds fetched
	New     int // new items they listed
	Saved   int // articles saved from them
}

// CheckFeeds checks the feeds due now and saves their new articles,
// without waiting for the server's next round.
func (c *Client) CheckFeeds(ctx context.Context) (*FeedCheck, error) {
	r, err := c.rpc.CheckFeeds(ctx, &pb.CheckFeedsRequest{})
	if err != nil {
		return nil, convert(err)
	}
	return &FeedCheck{Checked: int(r.GetChecked()), New: int(r.GetNewItems()), Saved: int(r.GetSaved())}, nil
}
