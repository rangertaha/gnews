// SPDX-License-Identifier: MIT

package client

import (
	"context"

	pb "github.com/rangertaha/newspaper/api/newspaper/v1"
)

// Counts is what a server's database holds.
type Counts struct {
	Articles, Stories, Entities int64
	Sites                       int64 // distinct sites with saved articles
	Sources, Feeds              int64
	CrawlRuns, Failures         int64
	Watches                     int64
	// Training pages: not labelled yet, labelled, labelled not an article.
	Pending, Reviewed, Rejected int64
}

// Counts counts what the server's database holds.
func (c *Client) Counts(ctx context.Context) (*Counts, error) {
	r, err := c.rpc.GetCounts(ctx, &pb.GetCountsRequest{})
	if err != nil {
		return nil, convert(err)
	}
	return &Counts{Articles: r.GetArticles(), Stories: r.GetStories(), Entities: r.GetEntities(), Sites: r.GetSites(),
		Sources: r.GetSources(), Feeds: r.GetFeeds(), CrawlRuns: r.GetCrawlRuns(), Failures: r.GetFailures(),
		Watches: r.GetWatches(), Pending: r.GetPending(), Reviewed: r.GetReviewed(), Rejected: r.GetRejected()}, nil
}

// RelatedEntity is an entity named with another.
type RelatedEntity struct {
	Entity   NamedEntity
	Together int     // articles naming both, of the entity's latest 500
	Score    float64 // together times pointwise mutual information
}

// RelatedEntities lists the entities named with entity id more often than
// chance; role "author" or "publisher" keeps only those links.
func (c *Client) RelatedEntities(ctx context.Context, id uint64, role string, limit int) ([]RelatedEntity, error) {
	r, err := c.rpc.RelatedEntities(ctx, &pb.RelatedEntitiesRequest{Id: id, Role: role, PageSize: int32(min(max(limit, 0), 100))})
	if err != nil {
		return nil, convert(err)
	}
	out := make([]RelatedEntity, len(r.GetEntities()))
	for i, e := range r.GetEntities() {
		out[i] = RelatedEntity{Entity: fromEntity(e.GetEntity()), Together: int(e.GetTogether()), Score: e.GetScore()}
	}
	return out, nil
}

// QualityReport measures how well the server's saved data is extracted:
// section (articles, urls, entities, topics) to figure name to
// {"value", "about"}.
func (c *Client) QualityReport(ctx context.Context) (map[string]any, error) {
	r, err := c.rpc.GetQualityReport(ctx, &pb.GetQualityReportRequest{})
	if err != nil {
		return nil, convert(err)
	}
	return r.GetReport().AsMap(), nil
}

// SiteProfile returns what the server learned about a site, nil when it
// knows nothing about it.
func (c *Client) SiteProfile(ctx context.Context, site string) (map[string]any, error) {
	r, err := c.rpc.GetSiteProfile(ctx, &pb.GetSiteProfileRequest{Site: site})
	if err != nil {
		return nil, convert(err)
	}
	if r.GetProfile() == nil {
		return nil, nil
	}
	return r.GetProfile().AsMap(), nil
}
