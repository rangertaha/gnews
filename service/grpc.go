// SPDX-License-Identifier: MIT

package service

import (
	"context"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"strconv"
	"strings"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/keepalive"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/reflection"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	pb "github.com/rangertaha/newspaper/api/newspaper/v1"
	"github.com/rangertaha/newspaper/store"
)

// watchInterval is how often WatchRun checks a run for changes.
var watchInterval = time.Second

// GRPCServer returns a gRPC server with the newspaper API, the standard
// health service and server reflection. Shut it down with StopGRPC.
func (s *Service) GRPCServer() *grpc.Server {
	srv := grpc.NewServer(
		grpc.ChainUnaryInterceptor(s.grpcRecover, s.grpcLog, s.grpcAuth),
		grpc.ChainStreamInterceptor(s.grpcStreamRecover, s.grpcStreamAuth),
		// Clients may ping every 30s to keep idle connections open.
		grpc.KeepaliveEnforcementPolicy(keepalive.EnforcementPolicy{MinTime: 30 * time.Second, PermitWithoutStream: true}),
		grpc.KeepaliveParams(keepalive.ServerParameters{MaxConnectionIdle: 15 * time.Minute}),
	)
	pb.RegisterNewspaperServiceServer(srv, &grpcAPI{s: s})
	s.health = health.NewServer()
	s.health.SetServingStatus("", healthpb.HealthCheckResponse_SERVING)
	s.health.SetServingStatus(pb.NewspaperService_ServiceDesc.ServiceName, healthpb.HealthCheckResponse_SERVING)
	healthpb.RegisterHealthServer(srv, s.health)
	reflection.Register(srv)
	return srv
}

// StopGRPC marks the server not serving, lets calls in flight finish until
// ctx is done, then closes it.
func (s *Service) StopGRPC(ctx context.Context, srv *grpc.Server) {
	if s.health != nil {
		s.health.Shutdown()
	}
	done := make(chan struct{})
	go func() { srv.GracefulStop(); close(done) }()
	select {
	case <-done:
	case <-ctx.Done():
		srv.Stop()
	}
}

// publicMethod reports whether a method needs no token: health checks and
// reflection.
func publicMethod(method string) bool {
	return strings.HasPrefix(method, "/grpc.health.v1.Health/") || strings.HasPrefix(method, "/grpc.reflection.")
}

func (s *Service) checkToken(ctx context.Context, method string) error {
	if s.cfg.APIToken == "" || publicMethod(method) {
		return nil
	}
	md, _ := metadata.FromIncomingContext(ctx)
	want := []byte("Bearer " + s.cfg.APIToken)
	for _, got := range md.Get("authorization") {
		if subtle.ConstantTimeCompare([]byte(got), want) == 1 {
			return nil
		}
	}
	return status.Error(codes.Unauthenticated, "missing or wrong API token")
}

func (s *Service) grpcAuth(ctx context.Context, req any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
	if err := s.checkToken(ctx, info.FullMethod); err != nil {
		return nil, err
	}
	return next(ctx, req)
}

func (s *Service) grpcStreamAuth(srv any, ss grpc.ServerStream, info *grpc.StreamServerInfo, next grpc.StreamHandler) error {
	if err := s.checkToken(ss.Context(), info.FullMethod); err != nil {
		return err
	}
	return next(srv, ss)
}

func (s *Service) grpcLog(ctx context.Context, req any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
	start := time.Now()
	resp, err := next(ctx, req)
	if !publicMethod(info.FullMethod) {
		s.log.Info("grpc", "method", info.FullMethod, "code", status.Code(err).String(), "ms", time.Since(start).Milliseconds())
	}
	return resp, err
}

// grpcRecover turns a panic in a handler into an Internal error, as
// net/http does for HTTP handlers.
func (s *Service) grpcRecover(ctx context.Context, req any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (resp any, err error) {
	defer func() {
		if r := recover(); r != nil {
			s.log.Error("grpc panic", "method", info.FullMethod, "panic", r)
			err = status.Error(codes.Internal, "internal error")
		}
	}()
	return next(ctx, req)
}

func (s *Service) grpcStreamRecover(srv any, ss grpc.ServerStream, info *grpc.StreamServerInfo, next grpc.StreamHandler) (err error) {
	defer func() {
		if r := recover(); r != nil {
			s.log.Error("grpc panic", "method", info.FullMethod, "panic", r)
			err = status.Error(codes.Internal, "internal error")
		}
	}()
	return next(srv, ss)
}

// grpcAPI implements pb.NewspaperServiceServer on a Service.
type grpcAPI struct {
	pb.UnimplementedNewspaperServiceServer
	s *Service
}

// grpcError maps service and store errors to status codes.
func (g *grpcAPI) grpcError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, store.ErrNotFound):
		return status.Error(codes.NotFound, "not found")
	case errors.Is(err, ErrInvalidRequest):
		return status.Error(codes.InvalidArgument, err.Error())
	case errors.Is(err, ErrNoSuchJob):
		return status.Error(codes.NotFound, err.Error())
	case errors.Is(err, ErrJobRunning):
		return status.Error(codes.FailedPrecondition, err.Error())
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return status.FromContextError(err).Err()
	}
	g.s.log.Error("grpc", "err", err)
	return status.Error(codes.Internal, "internal error")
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
	return 0, status.Error(codes.InvalidArgument, "page_token is not valid")
}

// pageSize applies a list's default and bounds.
func pageSize(n int32, def, maxSize int) (int, error) {
	switch {
	case n == 0:
		return def, nil
	case n < 0 || int(n) > maxSize:
		return 0, status.Errorf(codes.InvalidArgument, "page_size must be 1 to %d", maxSize)
	}
	return int(n), nil
}

func (g *grpcAPI) ListArticles(_ context.Context, req *pb.ListArticlesRequest) (*pb.ListArticlesResponse, error) {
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
		return nil, status.Error(codes.InvalidArgument, "order is not valid")
	}
	total, err := g.s.store.CountArticles(q)
	if err != nil {
		return nil, g.grpcError(err)
	}
	recs, err := g.s.store.ListArticles(q)
	if err != nil {
		return nil, g.grpcError(err)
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

func (g *grpcAPI) GetArticle(_ context.Context, req *pb.GetArticleRequest) (*pb.GetArticleResponse, error) {
	id, err := articleID(req.GetId())
	if err != nil {
		return nil, err
	}
	a, err := g.s.store.GetArticleByID(id)
	if err != nil {
		return nil, g.grpcError(err)
	}
	return &pb.GetArticleResponse{Article: articleProto(a, true)}, nil
}

func articleID(id uint64) (uint, error) {
	if id == 0 || id > 1<<32-1 {
		return 0, status.Error(codes.InvalidArgument, "id must be a positive article ID")
	}
	return uint(id), nil
}

func (g *grpcAPI) UpdateArticle(_ context.Context, req *pb.UpdateArticleRequest) (*pb.UpdateArticleResponse, error) {
	id, err := articleID(req.GetId())
	if err != nil {
		return nil, err
	}
	if err := g.s.store.SetFlags(id, req.Read, req.Starred); err != nil {
		return nil, g.grpcError(err)
	}
	a, err := g.s.store.GetArticleByID(id)
	if err != nil {
		return nil, g.grpcError(err)
	}
	return &pb.UpdateArticleResponse{Article: articleProto(a, false)}, nil
}

func (g *grpcAPI) DeleteArticle(_ context.Context, req *pb.DeleteArticleRequest) (*pb.DeleteArticleResponse, error) {
	id, err := articleID(req.GetId())
	if err != nil {
		return nil, err
	}
	ok, err := g.s.store.DeleteArticleByID(id)
	if err != nil {
		return nil, g.grpcError(err)
	}
	if !ok {
		return nil, status.Error(codes.NotFound, "not found")
	}
	return &pb.DeleteArticleResponse{}, nil
}

func (g *grpcAPI) FetchArticle(ctx context.Context, req *pb.FetchArticleRequest) (*pb.FetchArticleResponse, error) {
	a, err := g.s.Fetch(ctx, req.GetUrl(), req.Nlp == nil || req.GetNlp())
	switch {
	case err == nil:
		return &pb.FetchArticleResponse{Article: articleProto(a, true)}, nil
	case errors.Is(err, ErrInvalidRequest), errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return nil, g.grpcError(err)
	}
	// The site failed us: not our internal error.
	return nil, status.Error(codes.Unavailable, err.Error())
}

func (g *grpcAPI) ListSites(context.Context, *pb.ListSitesRequest) (*pb.ListSitesResponse, error) {
	sites, err := g.s.store.Sites()
	if err != nil {
		return nil, g.grpcError(err)
	}
	out := &pb.ListSitesResponse{Sites: make([]*pb.Site, len(sites))}
	for i, s := range sites {
		out.Sites[i] = &pb.Site{Site: s.Site, Articles: s.Articles, Unread: s.Unread, LatestTime: ts(s.Latest)}
	}
	return out, nil
}

func (g *grpcAPI) ListJobs(context.Context, *pb.ListJobsRequest) (*pb.ListJobsResponse, error) {
	jobs, err := g.s.Jobs()
	if err != nil {
		return nil, g.grpcError(err)
	}
	out := &pb.ListJobsResponse{Jobs: make([]*pb.Job, len(jobs))}
	for i, j := range jobs {
		out.Jobs[i] = &pb.Job{Name: j.Name, Kind: j.Kind, Target: j.Target, Schedule: j.Schedule, Running: j.Running,
			RunningSinceTime: tsp(j.Since), NextRunTime: tsp(j.NextRun), LastRun: runProto(j.LastRun)}
	}
	return out, nil
}

func (g *grpcAPI) RunJob(_ context.Context, req *pb.RunJobRequest) (*pb.RunJobResponse, error) {
	err := g.s.RunNow(req.GetName())
	if errors.Is(err, context.Canceled) {
		return nil, status.Error(codes.Unavailable, "the service is shutting down")
	}
	if err != nil {
		return nil, g.grpcError(err)
	}
	return &pb.RunJobResponse{}, nil
}

func (g *grpcAPI) ListRuns(_ context.Context, req *pb.ListRunsRequest) (*pb.ListRunsResponse, error) {
	if _, ok := g.s.jobs[req.GetJob()]; !ok && req.GetJob() != CollectJob {
		return nil, status.Error(codes.NotFound, "no such job")
	}
	n, err := pageSize(req.GetPageSize(), 20, 500)
	if err != nil {
		return nil, err
	}
	runs, err := g.s.store.ListRuns(req.GetJob(), n)
	if err != nil {
		return nil, g.grpcError(err)
	}
	out := &pb.ListRunsResponse{Runs: make([]*pb.Run, len(runs))}
	for i := range runs {
		out.Runs[i] = runProto(&runs[i])
	}
	return out, nil
}

func (g *grpcAPI) Collect(_ context.Context, req *pb.CollectRequest) (*pb.CollectResponse, error) {
	cr := CollectRequest{Site: req.GetSite(), OnlyHomepage: req.GetOnlyHomepage(), OnlyInPath: req.GetOnlyInPath(),
		Language: req.GetLanguage(), NLP: req.Nlp, Limit: int(req.GetLimit())}
	if q := req.GetGnews(); q != nil {
		cr.GNews = &GNewsQuery{Keyword: q.GetKeyword(), Topic: q.GetTopic(), Location: q.GetLocation(), Site: q.GetSite(),
			Country: q.GetCountry(), Language: q.GetLanguage(), Period: q.GetPeriod(),
			MaxResults: int(q.GetMaxResults()), Exclude: q.GetExcludeWebsites()}
	}
	if cr.Limit < 0 {
		return nil, status.Error(codes.InvalidArgument, "limit must not be negative")
	}
	run, err := g.s.StartCollect(cr)
	if errors.Is(err, context.Canceled) {
		return nil, status.Error(codes.Unavailable, "the service is shutting down")
	}
	if err != nil {
		return nil, g.grpcError(err)
	}
	return &pb.CollectResponse{Run: runProto(run)}, nil
}

func (g *grpcAPI) GetRun(_ context.Context, req *pb.GetRunRequest) (*pb.GetRunResponse, error) {
	id, err := articleID(req.GetId())
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, "id must be a positive run ID")
	}
	r, err := g.s.store.GetRun(id)
	if err != nil {
		return nil, g.grpcError(err)
	}
	return &pb.GetRunResponse{Run: runProto(r)}, nil
}

func (g *grpcAPI) WatchRun(req *pb.WatchRunRequest, stream grpc.ServerStreamingServer[pb.WatchRunResponse]) error {
	id, err := articleID(req.GetId())
	if err != nil {
		return status.Error(codes.InvalidArgument, "id must be a positive run ID")
	}
	ctx := stream.Context()
	var last *pb.Run
	for {
		r, err := g.s.store.GetRun(id)
		if err != nil {
			return g.grpcError(err)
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
			return status.FromContextError(ctx.Err()).Err()
		case <-time.After(watchInterval):
		}
	}
}

func sameRun(a, b *pb.Run) bool {
	return a.GetFound() == b.GetFound() && a.GetNew() == b.GetNew() && a.GetSaved() == b.GetSaved() &&
		a.GetFailed() == b.GetFailed() && a.GetSkipped() == b.GetSkipped() && a.GetError() == b.GetError() &&
		(a.GetFinishTime() == nil) == (b.GetFinishTime() == nil)
}

func (g *grpcAPI) ListFailures(_ context.Context, req *pb.ListFailuresRequest) (*pb.ListFailuresResponse, error) {
	n, err := pageSize(req.GetPageSize(), 100, 1000)
	if err != nil {
		return nil, err
	}
	fs, err := g.s.store.ListFailures(n)
	if err != nil {
		return nil, g.grpcError(err)
	}
	out := &pb.ListFailuresResponse{Failures: make([]*pb.Failure, len(fs))}
	for i, f := range fs {
		out.Failures[i] = &pb.Failure{Url: f.URL, Host: f.Host, Job: f.Job, Attempts: int32(f.Attempts), Cause: f.Cause,
			LastError: f.LastError, NextAttemptTime: ts(f.NextAttempt), GaveUp: f.GaveUp}
	}
	return out, nil
}
