// SPDX-License-Identifier: MIT

package service

import (
	"context"
	"errors"
	"fmt"
	"net/http/httptest"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	pb "github.com/rangertaha/newspaper/api/newspaper/v1"
	"github.com/rangertaha/newspaper/api/newspaper/v1/newspaperv1connect"
	"github.com/rangertaha/newspaper/store"
)

// rpcClient serves s over HTTP and returns an API client for it.
func rpcClient(t *testing.T, s *Service) newspaperv1connect.NewspaperServiceClient {
	t.Helper()
	srv := httptest.NewServer(s.Handler(nil))
	t.Cleanup(srv.Close)
	return newspaperv1connect.NewNewspaperServiceClient(srv.Client(), srv.URL)
}

func code(err error) connect.Code { return connect.CodeOf(err) }

func TestRPC(t *testing.T) {
	site := newFakeSite(t)
	cfg := testConfig(t, fmt.Sprintf("  - {name: fake, site: %q, schedule: '@yearly', only_homepage: true}", site.URL))
	s, _ := newTestService(t, cfg)
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	watchInterval = 10 * time.Millisecond
	c := rpcClient(t, s)
	ctx := context.Background()

	// Fetch one article, then collect the rest of the site and watch the run.
	f, err := c.FetchArticle(ctx, &pb.FetchArticleRequest{Url: site.URL + goodPath, Nlp: proto.Bool(false)})
	if err != nil || f.GetArticle().GetId() == 0 || f.GetArticle().GetText() == "" {
		t.Fatalf("fetch: %v %v", f, err)
	}
	if _, err := c.FetchArticle(ctx, &pb.FetchArticleRequest{Url: "nope"}); code(err) != connect.CodeInvalidArgument {
		t.Errorf("fetch bad URL: %v", err)
	}
	if _, err := c.FetchArticle(ctx, &pb.FetchArticleRequest{Url: site.URL + gonePath}); code(err) != connect.CodeUnavailable {
		t.Errorf("fetch 404: %v", err)
	}

	col, err := c.Collect(ctx, &pb.CollectRequest{Site: site.URL, OnlyHomepage: true, Nlp: proto.Bool(false)})
	if err != nil || col.GetRun().GetId() == 0 {
		t.Fatalf("collect: %v %v", col, err)
	}
	stream, err := c.WatchRun(ctx, &pb.WatchRunRequest{Id: col.GetRun().GetId()})
	if err != nil {
		t.Fatal(err)
	}
	var last *pb.Run
	for stream.Receive() {
		last = stream.Msg().GetRun()
	}
	if err := stream.Err(); err != nil {
		t.Fatal(err)
	}
	if last.GetFinishTime() == nil || last.GetFound() != 3 || last.GetNew() != 2 || last.GetSaved() != 1 {
		t.Errorf("watched run ended as %v", last)
	}
	if r, err := c.GetRun(ctx, &pb.GetRunRequest{Id: last.GetId()}); err != nil || r.GetRun().GetSaved() != 1 {
		t.Errorf("get run: %v %v", r, err)
	}
	for _, req := range []*pb.CollectRequest{
		{},
		{Site: "not a url"},
		{Site: "https://a.example", Limit: 9999},
	} {
		if _, err := c.Collect(ctx, req); code(err) != connect.CodeInvalidArgument {
			t.Errorf("collect %v: %v", req, err)
		}
	}

	// List with paging.
	page1, err := c.ListArticles(ctx, &pb.ListArticlesRequest{PageSize: 1})
	if err != nil || len(page1.GetArticles()) != 1 || page1.GetTotalSize() != 2 || page1.GetNextPageToken() == "" {
		t.Fatalf("page 1: %v %v", page1, err)
	}
	if page1.GetArticles()[0].GetText() != "" {
		t.Error("basic view has the text")
	}
	page2, err := c.ListArticles(ctx, &pb.ListArticlesRequest{PageSize: 1, PageToken: page1.GetNextPageToken(), View: pb.ArticleView_ARTICLE_VIEW_FULL})
	if err != nil || len(page2.GetArticles()) != 1 || page2.GetNextPageToken() != "" || page2.GetArticles()[0].GetText() == "" {
		t.Fatalf("page 2: %v %v", page2, err)
	}
	if page1.GetArticles()[0].GetId() == page2.GetArticles()[0].GetId() {
		t.Error("pages overlap")
	}
	for _, req := range []*pb.ListArticlesRequest{{PageSize: 501}, {PageToken: "garbage"}, {Order: 99}} {
		if _, err := c.ListArticles(ctx, req); code(err) != connect.CodeInvalidArgument {
			t.Errorf("list %v: %v", req, err)
		}
	}

	// Flags, get, delete.
	id := f.GetArticle().GetId()
	u, err := c.UpdateArticle(ctx, &pb.UpdateArticleRequest{Id: id, Read: proto.Bool(true), Starred: proto.Bool(true)})
	if err != nil || !u.GetArticle().GetRead() || !u.GetArticle().GetStarred() {
		t.Fatalf("update: %v %v", u, err)
	}
	if l, _ := c.ListArticles(ctx, &pb.ListArticlesRequest{UnreadOnly: true}); l.GetTotalSize() != 1 {
		t.Errorf("unread = %d", l.GetTotalSize())
	}
	if l, _ := c.ListArticles(ctx, &pb.ListArticlesRequest{StarredOnly: true}); l.GetTotalSize() != 1 {
		t.Errorf("starred = %d", l.GetTotalSize())
	}
	if g, err := c.GetArticle(ctx, &pb.GetArticleRequest{Id: id}); err != nil || g.GetArticle().GetUrl() != site.URL+goodPath {
		t.Errorf("get: %v %v", g, err)
	}
	for _, err := range []error{
		func() error { _, err := c.GetArticle(ctx, &pb.GetArticleRequest{Id: 9999}); return err }(),
		func() error { _, err := c.UpdateArticle(ctx, &pb.UpdateArticleRequest{Id: 9999}); return err }(),
	} {
		if code(err) != connect.CodeNotFound {
			t.Errorf("missing article: %v", err)
		}
	}
	if _, err := c.GetArticle(ctx, &pb.GetArticleRequest{}); code(err) != connect.CodeInvalidArgument {
		t.Errorf("id 0: %v", err)
	}
	if sites, err := c.ListSites(ctx, &pb.ListSitesRequest{}); err != nil || len(sites.GetSites()) != 1 || sites.GetSites()[0].GetArticles() != 2 {
		t.Errorf("sites: %v %v", sites, err)
	}
	if _, err := c.DeleteArticle(ctx, &pb.DeleteArticleRequest{Id: id}); err != nil {
		t.Errorf("delete: %v", err)
	}
	if _, err := c.DeleteArticle(ctx, &pb.DeleteArticleRequest{Id: id}); code(err) != connect.CodeNotFound {
		t.Errorf("delete again: %v", err)
	}

	// Jobs, runs, failures.
	jobs, err := c.ListJobs(ctx, &pb.ListJobsRequest{})
	if err != nil || len(jobs.GetJobs()) != 2 || jobs.GetJobs()[0].GetNextRunTime() == nil || jobs.GetJobs()[0].GetKind() != "site" ||
		jobs.GetJobs()[1].GetName() != SourcesJob || jobs.GetJobs()[1].GetKind() != "sources" {
		t.Fatalf("jobs: %v %v", jobs, err)
	}
	site.slow = make(chan struct{})
	if _, err := c.RunJob(ctx, &pb.RunJobRequest{Name: "fake"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.RunJob(ctx, &pb.RunJobRequest{Name: "fake"}); code(err) != connect.CodeFailedPrecondition {
		t.Errorf("run while running: %v", err)
	}
	close(site.slow)
	if _, err := c.RunJob(ctx, &pb.RunJobRequest{Name: "nope"}); code(err) != connect.CodeNotFound {
		t.Errorf("unknown job: %v", err)
	}
	if runs, err := c.ListRuns(ctx, &pb.ListRunsRequest{Job: CollectJob}); err != nil || len(runs.GetRuns()) != 1 {
		t.Errorf("collect runs: %v %v", runs, err)
	}
	if _, err := c.ListRuns(ctx, &pb.ListRunsRequest{Job: "nope"}); code(err) != connect.CodeNotFound {
		t.Errorf("runs of unknown job: %v", err)
	}
	if fl, err := c.ListFailures(ctx, &pb.ListFailuresRequest{}); err != nil || len(fl.GetFailures()) == 0 {
		t.Errorf("failures: %v %v", fl, err)
	}
	if _, err := c.WatchRun(ctx, &pb.WatchRunRequest{Id: 0}); err != nil {
		t.Errorf("watch is a stream; the error comes on Recv: %v", err)
	}
}

func TestRPCWatchMissingRun(t *testing.T) {
	s, st := newTestService(t, testConfig(t, "  - {name: a, site: 'https://a.example', schedule: '@yearly'}"))
	c := rpcClient(t, s)
	if l, err := c.ListArticles(context.Background(), &pb.ListArticlesRequest{}); err != nil || l.GetTotalSize() != 0 {
		t.Errorf("list: %v %v", l, err)
	}
	if n, _ := st.CountArticles(store.Query{}); n != 0 {
		t.Error("unexpected articles")
	}
	stream, err := c.WatchRun(context.Background(), &pb.WatchRunRequest{Id: 42})
	if err != nil {
		t.Fatal(err)
	}
	if stream.Receive() || code(stream.Err()) != connect.CodeNotFound {
		t.Errorf("watch missing run: %v", stream.Err())
	}
}

func TestSourcesRPC(t *testing.T) {
	site := newFakeSite(t)
	s, st := newTestService(t, testConfig(t, "  []\nsources: {schedule: '@yearly', activate_after: 2, exclude: [ads.example]}"))
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	watchInterval = 10 * time.Millisecond
	c := rpcClient(t, s)
	ctx := context.Background()

	// A client sends what its search found: two articles from one site, one
	// from another, one from an excluded site, and one from the fake site.
	res, err := c.AddArticles(ctx, &pb.AddArticlesRequest{
		Query: "google-news: transit",
		Articles: []*pb.ArticleLink{
			{Title: "a1", Url: "https://www.daily.example/1", Publisher: "Daily", PublisherUrl: "https://www.daily.example/"},
			{Title: "a2", Url: "https://daily.example/2", Publisher: "Daily", PublisherUrl: "https://daily.example"},
			{Title: "b1", Url: "https://herald.example/1", Publisher: "Herald"},
			{Title: "x", Url: "https://news.ads.example/x", Publisher: "Ads"},
			{Title: "transit", Url: site.URL + goodPath},
		},
		Nlp: proto.Bool(false),
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.GetNewSources() != 3 || res.GetActivated() != 1 || len(res.GetSources()) != 3 || res.GetRun() == nil {
		t.Fatalf("add articles: %v", res)
	}
	daily := res.GetSources()[0]
	if daily.GetDomain() != "daily.example" || daily.GetStatus() != pb.SourceStatus_SOURCE_STATUS_ACTIVE || daily.GetSentArticles() != 2 ||
		daily.GetQueries()[0] != "google-news: transit" || daily.GetName() != "Daily" || daily.GetOrigin() != store.OriginClient {
		t.Errorf("daily = %v", daily)
	}
	if h := res.GetSources()[1]; h.GetStatus() != pb.SourceStatus_SOURCE_STATUS_CANDIDATE || h.GetUrl() != "https://herald.example/" {
		t.Errorf("herald = %v", h)
	}
	if f := res.GetSources()[2]; f.GetUrl() != site.URL+"/" {
		t.Errorf("fake site = %v, want url %s/", f, site.URL)
	}
	stream, err := c.WatchRun(ctx, &pb.WatchRunRequest{Id: res.GetRun().GetId()})
	if err != nil {
		t.Fatal(err)
	}
	var last *pb.Run
	for stream.Receive() {
		last = stream.Msg().GetRun()
	}
	if last.GetJob() != ClientJob || last.GetSaved() != 1 || last.GetFinishTime() == nil {
		t.Errorf("save run = %v", last)
	}
	for _, req := range []*pb.AddArticlesRequest{
		{},
		{Articles: []*pb.ArticleLink{{Url: "ftp://x.example/1"}}},
	} {
		if _, err := c.AddArticles(ctx, req); code(err) != connect.CodeInvalidArgument {
			t.Errorf("add %v: %v", req, err)
		}
	}

	// Listing, approving, rejecting, pausing, adding, deleting.
	all, err := c.ListSources(ctx, &pb.ListSourcesRequest{})
	if err != nil || len(all.GetSources()) != 3 {
		t.Fatalf("list: %v %v", all, err)
	}
	cands, _ := c.ListSources(ctx, &pb.ListSourcesRequest{Status: pb.SourceStatus_SOURCE_STATUS_CANDIDATE})
	if len(cands.GetSources()) != 2 {
		t.Errorf("candidates = %v", cands)
	}
	fake := res.GetSources()[2].GetDomain()
	up, err := c.UpdateSource(ctx, &pb.UpdateSourceRequest{Domain: fake, Status: pb.SourceStatus_SOURCE_STATUS_ACTIVE})
	if err != nil || up.GetSource().GetStatus() != pb.SourceStatus_SOURCE_STATUS_ACTIVE || up.GetSource().GetSavedArticles() != 1 {
		t.Errorf("approve: %v %v", up, err)
	}
	if _, err := c.UpdateSource(ctx, &pb.UpdateSourceRequest{Domain: "herald.example", Status: pb.SourceStatus_SOURCE_STATUS_REJECTED}); err != nil {
		t.Error(err)
	}
	if _, err := c.UpdateSource(ctx, &pb.UpdateSourceRequest{Domain: "herald.example"}); code(err) != connect.CodeInvalidArgument {
		t.Errorf("no status: %v", err)
	}
	if _, err := c.UpdateSource(ctx, &pb.UpdateSourceRequest{Domain: "nowhere.example", Status: pb.SourceStatus_SOURCE_STATUS_PAUSED}); code(err) != connect.CodeNotFound {
		t.Errorf("unknown source: %v", err)
	}
	if _, err := c.UpdateSource(ctx, &pb.UpdateSourceRequest{Domain: "daily.example", Status: pb.SourceStatus_SOURCE_STATUS_PAUSED}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.AddSource(ctx, &pb.AddSourceRequest{Url: "nonsense"}); code(err) != connect.CodeInvalidArgument {
		t.Errorf("add nonsense: %v", err)
	}
	added, err := c.AddSource(ctx, &pb.AddSourceRequest{Url: "https://www.gazette.example/news/1", Name: "Gazette"})
	if err != nil || added.GetSource().GetStatus() != pb.SourceStatus_SOURCE_STATUS_ACTIVE || added.GetSource().GetOrigin() != store.OriginManual ||
		added.GetSource().GetUrl() != "https://www.gazette.example/" {
		t.Errorf("add: %v %v", added, err)
	}
	if _, err := c.DeleteSource(ctx, &pb.DeleteSourceRequest{Domain: "gazette.example"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.DeleteSource(ctx, &pb.DeleteSourceRequest{Domain: "gazette.example"}); code(err) != connect.CodeNotFound {
		t.Errorf("delete twice: %v", err)
	}

	// Crawling the active sources: the fake site, not the paused one. The
	// add above started a run of its own; one more by hand, and once both
	// end the fake site has been crawled and found its 3 links.
	if err := s.RunNow(SourcesJob); err != nil && !errors.Is(err, ErrJobRunning) {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		runs, _ := st.ListRuns(SourcesJob, 5)
		done, found := len(runs) > 0, 0
		for _, r := range runs {
			done = done && r.FinishedAt != nil
			found = max(found, r.Found)
			if r.FinishedAt != nil && r.Error != "" {
				t.Errorf("sources run = %+v", r)
			}
		}
		if done && found == 3 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("sources runs: %+v", runs)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if f, _ := st.GetNewsSource(fake); f.LastCrawl == nil {
		t.Errorf("fake site not marked crawled: %+v", f)
	}
	if d, _ := st.GetNewsSource("daily.example"); d.LastCrawl != nil {
		t.Error("a paused source was crawled")
	}

	// A source on its own schedule has its own job, and leaves the shared one.
	if _, err := c.AddSource(ctx, &pb.AddSourceRequest{Url: "https://wire.example", Schedule: "every so often"}); code(err) != connect.CodeInvalidArgument {
		t.Errorf("bad schedule: %v", err)
	}
	own, err := c.UpdateSource(ctx, &pb.UpdateSourceRequest{Domain: fake, Schedule: proto.String("@every 1h")})
	if err != nil || own.GetSource().GetSchedule() != "@every 1h" || own.GetSource().GetStatus() != pb.SourceStatus_SOURCE_STATUS_ACTIVE {
		t.Fatalf("set schedule: %v %v", own, err)
	}
	jobName := "source:" + fake
	jobs, _ := c.ListJobs(ctx, &pb.ListJobsRequest{})
	if n := len(jobs.GetJobs()); n != 2 || jobs.GetJobs()[1].GetName() != jobName || jobs.GetJobs()[1].GetKind() != "source" ||
		jobs.GetJobs()[1].GetSchedule() != "@every 1h" || jobs.GetJobs()[1].GetNextRunTime() == nil {
		t.Fatalf("jobs = %v", jobs)
	}
	if _, err := c.RunJob(ctx, &pb.RunJobRequest{Name: jobName}); err != nil {
		t.Fatal(err)
	}
	waitRun := func(job string, after uint) store.JobRun {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for {
			runs, _ := st.ListRuns(job, 1)
			if len(runs) == 1 && runs[0].ID > after && runs[0].FinishedAt != nil {
				return runs[0]
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s did not finish", job)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	if r := waitRun(jobName, 0); r.Error != "" || r.Found != 3 {
		t.Errorf("own run = %+v", r)
	}
	prev, _ := st.ListRuns(SourcesJob, 1)
	if _, err := c.RunJob(ctx, &pb.RunJobRequest{Name: SourcesJob}); err != nil {
		t.Fatal(err)
	}
	if r := waitRun(SourcesJob, prev[0].ID); r.Found != 0 { // nothing left for the shared schedule
		t.Errorf("shared run = %+v", r)
	}
	if _, err := c.UpdateSource(ctx, &pb.UpdateSourceRequest{Domain: fake, Status: pb.SourceStatus_SOURCE_STATUS_PAUSED}); err != nil {
		t.Fatal(err)
	}
	if jobs, _ := c.ListJobs(ctx, &pb.ListJobsRequest{}); len(jobs.GetJobs()) != 1 {
		t.Errorf("a paused source kept its job: %v", jobs)
	}
	added, err = c.AddSource(ctx, &pb.AddSourceRequest{Url: "wire.example", Schedule: "*/30 * * * *"})
	if err != nil || added.GetSource().GetSchedule() != "*/30 * * * *" {
		t.Errorf("add with schedule: %v %v", added, err)
	}
	if _, err := c.DeleteSource(ctx, &pb.DeleteSourceRequest{Domain: "wire.example"}); err != nil {
		t.Fatal(err)
	}
	if jobs, _ := c.ListJobs(ctx, &pb.ListJobsRequest{}); len(jobs.GetJobs()) != 1 {
		t.Errorf("a deleted source kept its job: %v", jobs)
	}
}

func TestSourcesFromFetchAndJobs(t *testing.T) {
	site := newFakeSite(t)
	ctx := context.Background()

	// An article added by URL makes its site an active source.
	s, _ := newTestService(t, testConfig(t, "  []"))
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	c := rpcClient(t, s)
	if _, err := c.FetchArticle(ctx, &pb.FetchArticleRequest{Url: site.URL + goodPath, Nlp: proto.Bool(false)}); err != nil {
		t.Fatal(err)
	}
	list, err := c.ListSources(ctx, &pb.ListSourcesRequest{})
	if err != nil || len(list.GetSources()) != 1 {
		t.Fatalf("list: %v %v", list, err)
	}
	if f := list.GetSources()[0]; f.GetOrigin() != store.OriginClient || f.GetStatus() != pb.SourceStatus_SOURCE_STATUS_ACTIVE || f.GetSavedArticles() != 1 {
		t.Errorf("fetched source = %v", f)
	}

	// A site a job crawls is listed as a source, and not recorded again.
	s2, _ := newTestService(t, testConfig(t, fmt.Sprintf("  - {name: fake, site: %q, schedule: '@yearly'}", site.URL)))
	if err := s2.Start(); err != nil {
		t.Fatal(err)
	}
	c2 := rpcClient(t, s2)
	if _, err := c2.FetchArticle(ctx, &pb.FetchArticleRequest{Url: site.URL + goodPath, Nlp: proto.Bool(false)}); err != nil {
		t.Fatal(err)
	}
	list, err = c2.ListSources(ctx, &pb.ListSourcesRequest{})
	if err != nil || len(list.GetSources()) != 1 {
		t.Fatalf("list: %v %v", list, err)
	}
	if j := list.GetSources()[0]; j.GetOrigin() != "job" || j.GetStatus() != pb.SourceStatus_SOURCE_STATUS_ACTIVE || j.GetSavedArticles() != 1 {
		t.Errorf("job source = %v", j)
	}
}
