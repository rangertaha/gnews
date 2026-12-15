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
	case errors.Is(err, ErrInvalidRequest):
		return newError(connect.CodeInvalidArgument, err.Error())
	case errors.Is(err, ErrNoSuchJob):
		return newError(connect.CodeNotFound, err.Error())
	case errors.Is(err, ErrJobRunning):
		return newError(connect.CodeFailedPrecondition, err.Error())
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
		out.Text = a.Text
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
		Unread: req.GetUnreadOnly(), Starred: req.GetStarredOnly()}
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
	for i := range recs {
		out.Articles[i] = articleProto(&recs[i], full)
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
		return &pb.GetArticleResponse{Article: articleProto(a, true)}, nil
	}
	id, err := articleID(req.GetId())
	if err != nil {
		return nil, err
	}
	a, err := g.s.store.GetArticleByID(id)
	if err != nil {
		return nil, g.rpcError(err)
	}
	return &pb.GetArticleResponse{Article: articleProto(a, true)}, nil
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
	return &pb.UpdateArticleResponse{Article: articleProto(a, false)}, nil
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
		return &pb.FetchArticleResponse{Article: articleProto(a, true)}, nil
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
	if _, ok := g.s.jobs[req.GetJob()]; !ok && req.GetJob() != CollectJob {
		return nil, newError(connect.CodeNotFound, "no such job")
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
	if q := req.GetGnews(); q != nil {
		cr.GNews = &GNewsQuery{Keyword: q.GetKeyword(), Topic: q.GetTopic(), Location: q.GetLocation(), Site: q.GetSite(),
			Country: q.GetCountry(), Language: q.GetLanguage(), Period: q.GetPeriod(),
			MaxResults: int(q.GetMaxResults()), Exclude: q.GetExcludeWebsites()}
	}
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

func (g *rpcAPI) ListSources(context.Context, *pb.ListSourcesRequest) (*pb.ListSourcesResponse, error) {
	src, err := g.s.store.ListSources()
	if err != nil {
		return nil, g.rpcError(err)
	}
	out := &pb.ListSourcesResponse{Sources: make([]*pb.Source, len(src))}
	for i, x := range src {
		out.Sources[i] = &pb.Source{Id: uint64(x.ID), Url: x.URL, Domain: x.Domain, Brand: x.Brand,
			Description: x.Description, Favicon: x.Favicon, LogoUrl: x.LogoURL, Categories: x.Categories,
			Feeds: x.Feeds, ArticleCount: int32(min(x.ArticleCount, 1<<31-1)), UpdateTime: ts(x.UpdatedAt)}
	}
	return out, nil
}
