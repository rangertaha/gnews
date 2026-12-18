// SPDX-License-Identifier: MIT

package service

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	pb "github.com/rangertaha/newspaper/api/newspaper/v1"
	"github.com/rangertaha/newspaper/api/newspaper/v1/newspaperv1connect"
	"github.com/rangertaha/newspaper/store"
)

// watchInterval is how often WatchRun checks a run for changes.
var watchInterval = time.Second

// rpcHandler returns the Connect handler for the API and the path to mount
// it on. It speaks the Connect, gRPC and gRPC-Web protocols, with protobuf
// or JSON bodies.
func (s *Service) rpcHandler() (string, http.Handler) {
	return newspaperv1connect.NewNewspaperServiceHandler(&rpcAPI{s: s},
		connect.WithInterceptors(rpcLogger{s.log}),
		connect.WithReadMaxBytes(maxBody),
		// Responses over 1 KiB are gzipped for clients that accept it (news
		// clients over HTTP, curl --compressed); requests may be gzipped.
		connect.WithCompressMinBytes(1024),
		connect.WithRecover(func(_ context.Context, spec connect.Spec, _ http.Header, p any) error {
			s.log.Error("rpc panic", "procedure", spec.Procedure, "panic", p)
			return newError(connect.CodeInternal, "internal error")
		}),
	)
}

// rpcLogger logs each call, like an access log, and bounds unary calls by
// apiTimeout.
type rpcLogger struct{ log *slog.Logger }

func (l rpcLogger) WrapUnary(next connect.UnaryFunc) connect.UnaryFunc {
	return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
		start := time.Now()
		ctx, cancel := context.WithTimeout(ctx, apiTimeout)
		defer cancel()
		resp, err := next(ctx, req)
		l.log.Info("rpc", "procedure", req.Spec().Procedure, "code", rpcCode(err), "ms", time.Since(start).Milliseconds())
		return resp, err
	}
}

func (l rpcLogger) WrapStreamingClient(next connect.StreamingClientFunc) connect.StreamingClientFunc {
	return next
}

func (l rpcLogger) WrapStreamingHandler(next connect.StreamingHandlerFunc) connect.StreamingHandlerFunc {
	return func(ctx context.Context, conn connect.StreamingHandlerConn) error {
		start := time.Now()
		err := next(ctx, conn)
		l.log.Info("rpc", "procedure", conn.Spec().Procedure, "code", rpcCode(err), "ms", time.Since(start).Milliseconds())
		return err
	}
}

func rpcCode(err error) string {
	if err == nil {
		return "ok"
	}
	return connect.CodeOf(err).String()
}

func newError(code connect.Code, msg string) error { return connect.NewError(code, errors.New(msg)) }

func newErrorf(code connect.Code, format string, args ...any) error {
	return connect.NewError(code, fmt.Errorf(format, args...))
}

// rpcAPI implements the Connect handler on a Service.
type rpcAPI struct {
	newspaperv1connect.UnimplementedNewspaperServiceHandler
	s *Service
}

// rpcError maps service and store errors to Connect codes.
func (g *rpcAPI) rpcError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, store.ErrNotFound):
		return newError(connect.CodeNotFound, "not found")
	case errors.Is(err, store.ErrRejected):
		return newError(connect.CodeFailedPrecondition, err.Error())
	case errors.Is(err, store.ErrInvalidSource):
		return newError(connect.CodeInvalidArgument, err.Error())
	case errors.Is(err, ErrInvalidRequest):
		return newError(connect.CodeInvalidArgument, err.Error())
	case errors.Is(err, ErrNoSuchJob):
		return newError(connect.CodeNotFound, err.Error())
	case errors.Is(err, ErrJobRunning), errors.Is(err, ErrWatchFromConfig), errors.Is(err, ErrNoConfigFile):
		return newError(connect.CodeFailedPrecondition, err.Error())
	case errors.Is(err, ErrWatchExists):
		return newError(connect.CodeAlreadyExists, err.Error())
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err // Connect maps these to canceled and deadline_exceeded
	}
	g.s.log.Error("grpc", "err", err)
	return newError(connect.CodeInternal, "internal error")
}

func ts(t time.Time) *timestamppb.Timestamp {
	if t.IsZero() {
		return nil
	}
	return timestamppb.New(t)
}

func tsp(t *time.Time) *timestamppb.Timestamp {
	if t == nil {
		return nil
	}
	return ts(*t)
}

func articleProto(a *store.Article, full bool) *pb.Article {
	out := &pb.Article{
		Id: uint64(a.ID), Url: a.URL, CanonicalUrl: a.CanonicalURL, Title: a.Title, Site: a.Site,
		Authors: a.Authors, PublishTime: tsp(a.PublishDate), Language: a.Language,
		Description: a.Description, Summary: a.Summary, Keywords: a.Keywords, TopImage: a.TopImage,
		WordCount: int32(min(a.WordCount, 1<<31-1)), SaveTime: ts(a.UpdatedAt), Read: a.Read, Starred: a.Starred,
	}
	for _, e := range a.Entities {
		out.Entities = append(out.Entities, &pb.Entity{Text: e.Text, Type: e.Type, Count: int32(min(e.Count, 1<<31-1))})
	}
	if full {
		out.Text = a.Text // the caller loaded it (store.LoadText)
	}
	return out
}

// article is articleProto with the watches that matched it.
func (g *rpcAPI) article(a *store.Article, full bool) *pb.Article {
	if full {
		g.s.store.LoadText(a)
	}
	out := articleProto(a, full)
	if w, err := g.s.store.ArticleWatches([]uint{a.ID}); err == nil {
		out.Watches = w[a.ID]
	}
	return out
}

func runProto(r *store.JobRun) *pb.Run {
	if r == nil {
		return nil
	}
	return &pb.Run{
		Id: uint64(r.ID), Job: r.Job, Trigger: r.Trigger, StartTime: ts(r.StartedAt), FinishTime: tsp(r.FinishedAt),
		Found: int32(r.Found), New: int32(r.New), Saved: int32(r.Saved), Failed: int32(r.Failed),
		Skipped: int32(r.Skipped), Error: r.Error,
	}
}

// Page tokens are opaque to clients; inside they hold the next offset.
func pageToken(offset int) string {
	return base64.RawURLEncoding.EncodeToString([]byte("o" + strconv.Itoa(offset)))
}

func parsePageToken(tok string) (int, error) {
	if tok == "" {
		return 0, nil
	}
	b, err := base64.RawURLEncoding.DecodeString(tok)
	if err == nil && len(b) > 1 && b[0] == 'o' {
		if n, err := strconv.Atoi(string(b[1:])); err == nil && n >= 0 {
			return n, nil
		}
	}
	return 0, newError(connect.CodeInvalidArgument, "page_token is not valid")
}

// pageSize applies a list's default and bounds.
func pageSize(n int32, def, maxSize int) (int, error) {
	switch {
	case n == 0:
		return def, nil
	case n < 0 || int(n) > maxSize:
		return 0, newErrorf(connect.CodeInvalidArgument, "page_size must be 1 to %d", maxSize)
	}
	return int(n), nil
}

func (g *rpcAPI) ListArticles(_ context.Context, req *pb.ListArticlesRequest) (*pb.ListArticlesResponse, error) {
	q := store.Query{Site: req.GetSite(), Language: req.GetLanguage(), Search: req.GetSearch(),
		Unread: req.GetUnreadOnly(), Starred: req.GetStarredOnly(), Watch: req.GetWatch(),
		Entity: req.GetEntity(), EntityType: req.GetEntityType()}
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
	if req.GetUntil() != nil {
		q.Until = req.GetUntil().AsTime()
	}
	switch req.GetOrder() {
	case pb.ArticleOrder_ARTICLE_ORDER_UNSPECIFIED, pb.ArticleOrder_ARTICLE_ORDER_PUBLISHED:
		q.Order = "published"
	case pb.ArticleOrder_ARTICLE_ORDER_SAVED:
		q.Order = "saved"
	case pb.ArticleOrder_ARTICLE_ORDER_TITLE:
		q.Order = "title"
	default:
		return nil, newError(connect.CodeInvalidArgument, "order is not valid")
	}
	total, err := g.s.store.CountArticles(q)
	if err != nil {
		return nil, g.rpcError(err)
	}
	recs, err := g.s.store.ListArticles(q)
	if err != nil {
		return nil, g.rpcError(err)
	}
	full := req.GetView() == pb.ArticleView_ARTICLE_VIEW_FULL
	out := &pb.ListArticlesResponse{TotalSize: total, Articles: make([]*pb.Article, len(recs))}
	ids := make([]uint, len(recs))
	for i := range recs {
		if full {
			g.s.store.LoadText(&recs[i])
		}
		out.Articles[i] = articleProto(&recs[i], full)
		ids[i] = recs[i].ID
	}
	watches, err := g.s.store.ArticleWatches(ids)
	if err != nil {
		return nil, g.rpcError(err)
	}
	for i := range recs {
		out.Articles[i].Watches = watches[recs[i].ID]
	}
	if next := q.Offset + len(recs); int64(next) < total && len(recs) > 0 {
		out.NextPageToken = pageToken(next)
	}
	return out, nil
}

func (g *rpcAPI) GetArticle(_ context.Context, req *pb.GetArticleRequest) (*pb.GetArticleResponse, error) {
	if req.GetId() == 0 && req.GetUrl() != "" {
		a, err := g.s.store.GetArticle(req.GetUrl())
		if err != nil {
			return nil, g.rpcError(err)
		}
		return &pb.GetArticleResponse{Article: g.article(a, true)}, nil
	}
	id, err := articleID(req.GetId())
	if err != nil {
		return nil, err
	}
	a, err := g.s.store.GetArticleByID(id)
	if err != nil {
		return nil, g.rpcError(err)
	}
	return &pb.GetArticleResponse{Article: g.article(a, true)}, nil
}

func articleID(id uint64) (uint, error) {
	if id == 0 || id > 1<<32-1 {
		return 0, newError(connect.CodeInvalidArgument, "id must be a positive article ID")
	}
	return uint(id), nil
}

func (g *rpcAPI) UpdateArticle(_ context.Context, req *pb.UpdateArticleRequest) (*pb.UpdateArticleResponse, error) {
	id, err := articleID(req.GetId())
	if err != nil {
		return nil, err
	}
	if err := g.s.store.SetFlags(id, req.Read, req.Starred); err != nil {
		return nil, g.rpcError(err)
	}
	a, err := g.s.store.GetArticleByID(id)
	if err != nil {
		return nil, g.rpcError(err)
	}
	return &pb.UpdateArticleResponse{Article: g.article(a, false)}, nil
}

func (g *rpcAPI) DeleteArticle(_ context.Context, req *pb.DeleteArticleRequest) (*pb.DeleteArticleResponse, error) {
	id, err := articleID(req.GetId())
	if err != nil {
		return nil, err
	}
	ok, err := g.s.store.DeleteArticleByID(id)
	if err != nil {
		return nil, g.rpcError(err)
	}
	if !ok {
		return nil, newError(connect.CodeNotFound, "not found")
	}
	return &pb.DeleteArticleResponse{}, nil
}

func (g *rpcAPI) FetchArticle(ctx context.Context, req *pb.FetchArticleRequest) (*pb.FetchArticleResponse, error) {
	a, err := g.s.Fetch(ctx, req.GetUrl(), req.Nlp == nil || req.GetNlp())
	switch {
	case err == nil:
		return &pb.FetchArticleResponse{Article: g.article(a, true)}, nil
	case errors.Is(err, ErrInvalidRequest), errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return nil, g.rpcError(err)
	}
	// The site failed us: not our internal error.
	return nil, newError(connect.CodeUnavailable, err.Error())
}

func (g *rpcAPI) ListSites(context.Context, *pb.ListSitesRequest) (*pb.ListSitesResponse, error) {
	sites, err := g.s.store.Sites()
	if err != nil {
		return nil, g.rpcError(err)
	}
	out := &pb.ListSitesResponse{Sites: make([]*pb.Site, len(sites))}
	for i, s := range sites {
		out.Sites[i] = &pb.Site{Site: s.Site, Articles: s.Articles, Unread: s.Unread, LatestTime: ts(s.Latest)}
	}
	return out, nil
}

func (g *rpcAPI) ListJobs(context.Context, *pb.ListJobsRequest) (*pb.ListJobsResponse, error) {
	jobs, err := g.s.Jobs()
	if err != nil {
		return nil, g.rpcError(err)
	}
	out := &pb.ListJobsResponse{Jobs: make([]*pb.Job, len(jobs))}
	for i, j := range jobs {
		out.Jobs[i] = &pb.Job{Name: j.Name, Kind: j.Kind, Target: j.Target, Schedule: j.Schedule, Running: j.Running,
			RunningSinceTime: tsp(j.Since), NextRunTime: tsp(j.NextRun), LastRun: runProto(j.LastRun)}
	}
	return out, nil
}

func (g *rpcAPI) RunJob(_ context.Context, req *pb.RunJobRequest) (*pb.RunJobResponse, error) {
	err := g.s.RunNow(req.GetName())
	if errors.Is(err, context.Canceled) {
		return nil, newError(connect.CodeUnavailable, "the service is shutting down")
	}
	if err != nil {
		return nil, g.rpcError(err)
	}
	return &pb.RunJobResponse{}, nil
}

func (g *rpcAPI) ListRuns(_ context.Context, req *pb.ListRunsRequest) (*pb.ListRunsResponse, error) {
	if j := req.GetJob(); j != "" && j != CollectJob && j != ClientJob {
		if _, ok := g.s.job(j); !ok {
			return nil, newError(connect.CodeNotFound, "no such job")
		}
	}
	n, err := pageSize(req.GetPageSize(), 20, 500)
	if err != nil {
		return nil, err
	}
	runs, err := g.s.store.ListRuns(req.GetJob(), n)
	if err != nil {
		return nil, g.rpcError(err)
	}
	out := &pb.ListRunsResponse{Runs: make([]*pb.Run, len(runs))}
	for i := range runs {
		out.Runs[i] = runProto(&runs[i])
	}
	return out, nil
}

func (g *rpcAPI) Collect(_ context.Context, req *pb.CollectRequest) (*pb.CollectResponse, error) {
	cr := CollectRequest{Site: req.GetSite(), OnlyHomepage: req.GetOnlyHomepage(), OnlyInPath: req.GetOnlyInPath(),
		Language: req.GetLanguage(), NLP: req.Nlp, Limit: int(req.GetLimit())}
	if cr.Limit < 0 {
		return nil, newError(connect.CodeInvalidArgument, "limit must not be negative")
	}
	run, err := g.s.StartCollect(cr)
	if errors.Is(err, context.Canceled) {
		return nil, newError(connect.CodeUnavailable, "the service is shutting down")
	}
	if err != nil {
		return nil, g.rpcError(err)
	}
	return &pb.CollectResponse{Run: runProto(run)}, nil
}

func (g *rpcAPI) GetRun(_ context.Context, req *pb.GetRunRequest) (*pb.GetRunResponse, error) {
	id, err := articleID(req.GetId())
	if err != nil {
		return nil, newError(connect.CodeInvalidArgument, "id must be a positive run ID")
	}
	r, err := g.s.store.GetRun(id)
	if err != nil {
		return nil, g.rpcError(err)
	}
	return &pb.GetRunResponse{Run: runProto(r)}, nil
}

func (g *rpcAPI) WatchRun(ctx context.Context, req *pb.WatchRunRequest, stream *connect.ServerStream[pb.WatchRunResponse]) error {
	id, err := articleID(req.GetId())
	if err != nil {
		return newError(connect.CodeInvalidArgument, "id must be a positive run ID")
	}
	var last *pb.Run
	for {
		r, err := g.s.store.GetRun(id)
		if err != nil {
			return g.rpcError(err)
		}
		cur := runProto(r)
		if last == nil || !sameRun(last, cur) {
			if err := stream.Send(&pb.WatchRunResponse{Run: cur}); err != nil {
				return err
			}
			last = cur
		}
		if cur.GetFinishTime() != nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(watchInterval):
		}
	}
}

func sameRun(a, b *pb.Run) bool {
	return a.GetFound() == b.GetFound() && a.GetNew() == b.GetNew() && a.GetSaved() == b.GetSaved() &&
		a.GetFailed() == b.GetFailed() && a.GetSkipped() == b.GetSkipped() && a.GetError() == b.GetError() &&
		(a.GetFinishTime() == nil) == (b.GetFinishTime() == nil)
}

func (g *rpcAPI) ListFailures(_ context.Context, req *pb.ListFailuresRequest) (*pb.ListFailuresResponse, error) {
	n, err := pageSize(req.GetPageSize(), 100, 1000)
	if err != nil {
		return nil, err
	}
	fs, err := g.s.store.ListFailures(n)
	if err != nil {
		return nil, g.rpcError(err)
	}
	out := &pb.ListFailuresResponse{Failures: make([]*pb.Failure, len(fs))}
	for i, f := range fs {
		out.Failures[i] = &pb.Failure{Url: f.URL, Host: f.Host, Job: f.Job, Attempts: int32(f.Attempts), Cause: f.Cause,
			LastError: f.LastError, NextAttemptTime: ts(f.NextAttempt), GaveUp: f.GaveUp}
	}
	return out, nil
}

var sourceStatuses = map[string]pb.SourceStatus{
	store.SourceCandidate: pb.SourceStatus_SOURCE_STATUS_CANDIDATE,
	store.SourceActive:    pb.SourceStatus_SOURCE_STATUS_ACTIVE,
	store.SourcePaused:    pb.SourceStatus_SOURCE_STATUS_PAUSED,
	store.SourceRejected:  pb.SourceStatus_SOURCE_STATUS_REJECTED,
}

func sourceStatus(st pb.SourceStatus) (string, bool) {
	for k, v := range sourceStatuses {
		if v == st {
			return k, true
		}
	}
	return "", false
}

// sourceInfo is what the API adds to a news source: its saved articles and
// what its last crawl learned.
type sourceInfo struct {
	articles map[string]int64
	built    map[string]*store.Source
}

func (g *rpcAPI) sourceInfo() (*sourceInfo, error) {
	sites, err := g.s.store.Sites()
	if err != nil {
		return nil, err
	}
	built, err := g.s.store.ListSources() // newest first
	if err != nil {
		return nil, err
	}
	in := &sourceInfo{articles: map[string]int64{}, built: map[string]*store.Source{}}
	for _, x := range sites {
		if d, err := store.SiteDomain(x.Site); err == nil {
			in.articles[d] += x.Articles
		}
	}
	for i := range built {
		if d, err := store.SiteDomain(built[i].URL); err == nil && in.built[d] == nil {
			in.built[d] = &built[i]
		}
	}
	return in, nil
}

func (in *sourceInfo) proto(x *store.NewsSource) *pb.Source {
	p := &pb.Source{Domain: x.Domain, Url: x.URL, Name: x.Name, Status: sourceStatuses[x.Status], Origin: x.Origin,
		SentArticles: int32(min(x.Sent, 1<<31-1)), Queries: x.Queries, Country: x.Country,
		FirstSeenTime: ts(x.FirstSeen), LastSeenTime: ts(x.LastSeen), LastCrawlTime: tsp(x.LastCrawl),
		LastError: x.LastError, SavedArticles: in.articles[x.Domain], Schedule: x.Schedule,
		WatchMatches: int32(min(x.Matches, 1<<31-1)), LastMatchTime: tsp(x.LastMatch),
		Score: x.Score, Crawls: int32(min(x.Crawls, 1<<31-1)), SavedPerCrawl: x.SavedAvg, MatchedPerCrawl: x.MatchedAvg,
		Reliability: x.Reliability, Reason: x.Reason}
	if b := in.built[x.Domain]; b != nil {
		p.Brand, p.Description, p.Favicon, p.LogoUrl = b.Brand, b.Description, b.Favicon, b.LogoURL
		p.Categories, p.Feeds = b.Categories, b.Feeds
		if p.Name == "" {
			p.Name = b.Brand
		}
	}
	return p
}

func (g *rpcAPI) AddArticles(_ context.Context, req *pb.AddArticlesRequest) (*pb.AddArticlesResponse, error) {
	links := make([]ArticleLink, len(req.GetArticles()))
	for i, r := range req.GetArticles() {
		links[i] = ArticleLink{Title: r.GetTitle(), URL: r.GetUrl(), Publisher: r.GetPublisher(),
			PublisherURL: r.GetPublisherUrl(), Country: r.GetCountry(), Language: r.GetLanguage()}
		if t := r.GetPublishTime(); t != nil {
			links[i].Published = t.AsTime()
		}
	}
	res, err := g.s.AddArticles(req.GetQuery(), links, req.Nlp)
	if errors.Is(err, context.Canceled) {
		return nil, newError(connect.CodeUnavailable, "the service is shutting down")
	}
	if err != nil {
		return nil, g.rpcError(err)
	}
	in, err := g.sourceInfo()
	if err != nil {
		return nil, g.rpcError(err)
	}
	out := &pb.AddArticlesResponse{NewSources: int32(res.NewSources), Activated: int32(res.Activated), Run: runProto(res.Run)}
	for i := range res.Sources {
		out.Sources = append(out.Sources, in.proto(&res.Sources[i]))
	}
	return out, nil
}

func (g *rpcAPI) ListSources(_ context.Context, req *pb.ListSourcesRequest) (*pb.ListSourcesResponse, error) {
	status := ""
	if req.GetStatus() != pb.SourceStatus_SOURCE_STATUS_UNSPECIFIED {
		var ok bool
		if status, ok = sourceStatus(req.GetStatus()); !ok {
			return nil, newError(connect.CodeInvalidArgument, "unknown status")
		}
	}
	sources, err := g.s.store.ListNewsSources(status)
	if err != nil {
		return nil, g.rpcError(err)
	}
	in, err := g.sourceInfo()
	if err != nil {
		return nil, g.rpcError(err)
	}
	out := &pb.ListSourcesResponse{}
	have := map[string]bool{}
	for i := range sources {
		out.Sources = append(out.Sources, in.proto(&sources[i]))
		have[sources[i].Domain] = true
	}
	// The sites the configured jobs crawl are sources too, always active.
	if status == "" || status == store.SourceActive {
		for _, j := range g.s.conf().Jobs {
			d, err := store.SiteDomain(j.Site)
			if err != nil || have[d] {
				continue
			}
			have[d] = true
			out.Sources = append(out.Sources, in.proto(&store.NewsSource{Domain: d, URL: j.Site, Status: store.SourceActive, Origin: "job"}))
		}
	}
	return out, nil
}

func (g *rpcAPI) sourceReply(src *store.NewsSource) (*pb.Source, error) {
	in, err := g.sourceInfo()
	if err != nil {
		return nil, g.rpcError(err)
	}
	return in.proto(src), nil
}

func (g *rpcAPI) AddSource(_ context.Context, req *pb.AddSourceRequest) (*pb.AddSourceResponse, error) {
	src, err := g.s.AddSource(req.GetUrl(), req.GetName(), req.GetSchedule())
	if err != nil {
		return nil, g.rpcError(err)
	}
	p, err := g.sourceReply(src)
	if err != nil {
		return nil, err
	}
	return &pb.AddSourceResponse{Source: p}, nil
}

func (g *rpcAPI) ImportSources(_ context.Context, req *pb.ImportSourcesRequest) (*pb.ImportSourcesResponse, error) {
	seeds := make([]store.SourceSeed, 0, len(req.GetSources()))
	for _, sd := range req.GetSources() {
		seeds = append(seeds, store.SourceSeed{URL: sd.GetUrl(), Name: sd.GetName(), Country: sd.GetCountry()})
	}
	added, existing, invalid, err := g.s.ImportSources(seeds, req.GetApprove())
	if err != nil {
		return nil, g.rpcError(err)
	}
	return &pb.ImportSourcesResponse{Added: int32(added), Existing: int32(existing), Invalid: int32(invalid)}, nil
}

func (g *rpcAPI) UpdateSource(_ context.Context, req *pb.UpdateSourceRequest) (*pb.UpdateSourceResponse, error) {
	var status *string
	if req.GetStatus() != pb.SourceStatus_SOURCE_STATUS_UNSPECIFIED {
		st, ok := sourceStatus(req.GetStatus())
		if !ok {
			return nil, newError(connect.CodeInvalidArgument, "status must be candidate, active, paused or rejected")
		}
		status = &st
	}
	src, err := g.s.UpdateSource(req.GetDomain(), status, req.Schedule)
	if err != nil {
		return nil, g.rpcError(err)
	}
	p, err := g.sourceReply(src)
	if err != nil {
		return nil, err
	}
	return &pb.UpdateSourceResponse{Source: p}, nil
}

func (g *rpcAPI) RejectSource(_ context.Context, req *pb.RejectSourceRequest) (*pb.RejectSourceResponse, error) {
	src, n, err := g.s.RejectSource(req.GetDomain(), req.GetReason(), req.GetPurge())
	if err != nil {
		return nil, g.rpcError(err)
	}
	p, err := g.sourceReply(src)
	if err != nil {
		return nil, err
	}
	return &pb.RejectSourceResponse{Source: p, Purged: int32(min(n, 1<<31-1))}, nil
}

func (g *rpcAPI) DeleteSource(_ context.Context, req *pb.DeleteSourceRequest) (*pb.DeleteSourceResponse, error) {
	if err := g.s.DeleteSource(req.GetDomain()); err != nil {
		return nil, g.rpcError(err)
	}
	return &pb.DeleteSourceResponse{}, nil
}

func (g *rpcAPI) ListWatches(context.Context, *pb.ListWatchesRequest) (*pb.ListWatchesResponse, error) {
	stats, err := g.s.store.WatchStats()
	if err != nil {
		return nil, g.rpcError(err)
	}
	out := &pb.ListWatchesResponse{Watches: []*pb.Watch{}}
	for _, w := range g.s.watchList() {
		out.Watches = append(out.Watches, watchProto(&w, stats[w.Name]))
	}
	return out, nil
}

func watchProto(w *Watch, st store.WatchStats) *pb.Watch {
	pw := &pb.Watch{Name: w.Name, Keywords: w.Keywords, Regex: w.Regex, In: w.In, Sites: w.Sites,
		Notify: *w.Notify, Matches: st.Matches, Topics: w.Topics, Entities: w.Entities, Origin: w.Origin}
	if !st.LastMatch.IsZero() {
		pw.LastMatchTime = ts(st.LastMatch)
	}
	return pw
}

func watchFromProto(pw *pb.Watch) Watch {
	notify := pw.GetNotify()
	return Watch{Name: pw.GetName(), Keywords: pw.GetKeywords(), Regex: pw.GetRegex(), Topics: pw.GetTopics(),
		Entities: pw.GetEntities(), In: pw.GetIn(), Sites: pw.GetSites(), Notify: &notify}
}

func (g *rpcAPI) AddWatch(_ context.Context, req *pb.AddWatchRequest) (*pb.AddWatchResponse, error) {
	w, err := g.s.AddWatch(watchFromProto(req.GetWatch()))
	if err != nil {
		return nil, g.rpcError(err)
	}
	return &pb.AddWatchResponse{Watch: watchProto(w, store.WatchStats{})}, nil
}

func (g *rpcAPI) UpdateWatch(_ context.Context, req *pb.UpdateWatchRequest) (*pb.UpdateWatchResponse, error) {
	w, err := g.s.UpdateWatch(watchFromProto(req.GetWatch()))
	if err != nil {
		return nil, g.rpcError(err)
	}
	stats, _ := g.s.store.WatchStats()
	return &pb.UpdateWatchResponse{Watch: watchProto(w, stats[w.Name])}, nil
}

func configProto(st ConfigState) *pb.ServerConfig {
	out := &pb.ServerConfig{File: st.File, FileYaml: st.FileYAML, EffectiveYaml: st.Effective, Restart: st.Restart,
		Overrides: []*pb.ConfigOverride{}}
	for _, o := range st.Overrides {
		out.Overrides = append(out.Overrides, &pb.ConfigOverride{Path: o.Path, Value: o.Value, UpdateTime: ts(o.UpdatedAt)})
	}
	return out
}

func (g *rpcAPI) GetConfig(context.Context, *pb.GetConfigRequest) (*pb.GetConfigResponse, error) {
	st, err := g.s.Config()
	if err != nil {
		return nil, g.rpcError(err)
	}
	return &pb.GetConfigResponse{Config: configProto(st)}, nil
}

func (g *rpcAPI) UpdateConfig(_ context.Context, req *pb.UpdateConfigRequest) (*pb.UpdateConfigResponse, error) {
	st, err := g.s.UpdateConfig(req.GetSet(), req.GetResetPaths())
	if err != nil {
		return nil, g.rpcError(err)
	}
	return &pb.UpdateConfigResponse{Config: configProto(st)}, nil
}

func (g *rpcAPI) DeleteWatch(_ context.Context, req *pb.DeleteWatchRequest) (*pb.DeleteWatchResponse, error) {
	if err := g.s.DeleteWatch(req.GetName()); err != nil {
		return nil, g.rpcError(err)
	}
	return &pb.DeleteWatchResponse{}, nil
}

func trainingPageProto(p *store.TrainingPage) *pb.TrainingPage {
	return &pb.TrainingPage{Id: uint64(p.ID), Url: p.URL, Language: p.Language, Reason: p.Reason,
		Labeled: p.Labeled(), NotArticle: p.NotArticle, LabeledBy: p.LabeledBy, CreateTime: ts(p.CreatedAt)}
}

func (g *rpcAPI) GetTrainingStatus(context.Context, *pb.GetTrainingStatusRequest) (*pb.GetTrainingStatusResponse, error) {
	l, u, err := g.s.store.TrainingCounts()
	if err != nil {
		return nil, g.rpcError(err)
	}
	out := &pb.GetTrainingStatusResponse{Labeled: l, Unlabeled: u, BodyModel: "shipped", LinkModelExamples: g.s.links.Examples()}
	g.s.bodyMu.Lock()
	if g.s.body != nil {
		out.BodyModel = "trained"
		out.BodyModelPages, out.BodyModelF1, out.ShippedModelF1 = g.s.bodyInfo.pages, g.s.bodyInfo.f1, g.s.bodyInfo.shippedF1
		out.BodyModelTime = ts(g.s.bodyInfo.at)
	}
	g.s.bodyMu.Unlock()
	return out, nil
}

func (g *rpcAPI) ListTrainingPages(_ context.Context, req *pb.ListTrainingPagesRequest) (*pb.ListTrainingPagesResponse, error) {
	n, err := pageSize(req.GetPageSize(), 20, 500)
	if err != nil {
		return nil, err
	}
	pages, err := g.s.store.TrainingPages(req.GetLabeled(), n)
	if err != nil {
		return nil, g.rpcError(err)
	}
	out := &pb.ListTrainingPagesResponse{Pages: make([]*pb.TrainingPage, len(pages))}
	for i := range pages {
		out.Pages[i] = trainingPageProto(&pages[i])
	}
	return out, nil
}

func trainingID(id uint64) (uint, error) {
	if id == 0 || id > 1<<32-1 {
		return 0, newError(connect.CodeInvalidArgument, "id must be a positive training page ID")
	}
	return uint(id), nil
}

func (g *rpcAPI) GetTrainingPage(_ context.Context, req *pb.GetTrainingPageRequest) (*pb.GetTrainingPageResponse, error) {
	id, err := trainingID(req.GetId())
	if err != nil {
		return nil, err
	}
	p, err := g.s.store.GetTrainingPage(id)
	if err != nil {
		return nil, g.rpcError(err)
	}
	blocks, err := g.s.TrainingBlocks(p)
	if err != nil {
		return nil, g.rpcError(err)
	}
	out := &pb.GetTrainingPageResponse{Page: trainingPageProto(p), Blocks: make([]*pb.TextBlock, len(blocks))}
	for i, b := range blocks {
		out.Blocks[i] = &pb.TextBlock{Index: int32(b.Index), Tag: b.Tag, Text: b.Text, Score: b.Score,
			Extracted: b.Extracted, Labeled: b.Labeled}
	}
	return out, nil
}

func (g *rpcAPI) LabelTrainingPage(_ context.Context, req *pb.LabelTrainingPageRequest) (*pb.LabelTrainingPageResponse, error) {
	id, err := trainingID(req.GetId())
	if err != nil {
		return nil, err
	}
	blocks := make([]int, len(req.GetBlocks()))
	for i, b := range req.GetBlocks() {
		blocks[i] = int(b)
	}
	p, err := g.s.LabelPage(id, blocks, req.GetNotArticle(), req.GetLabeledBy())
	if err != nil {
		return nil, g.rpcError(err)
	}
	return &pb.LabelTrainingPageResponse{Page: trainingPageProto(p)}, nil
}

func (g *rpcAPI) TrainBodyModel(ctx context.Context, _ *pb.TrainBodyModelRequest) (*pb.TrainBodyModelResponse, error) {
	r, err := g.s.TrainBody(ctx)
	if err != nil {
		return nil, g.rpcError(err)
	}
	return &pb.TrainBodyModelResponse{Labeled: int32(r.Labeled), Train: int32(r.Train), Holdout: int32(r.Holdout),
		F1: r.F1, ShippedF1: r.ShippedF1, CurrentF1: r.CurrentF1, Accepted: r.Accepted, Reason: r.Reason}, nil
}
