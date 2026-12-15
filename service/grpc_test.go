// SPDX-License-Identifier: MIT

package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/proto"

	pb "github.com/rangertaha/newspaper/api/newspaper/v1"
	"github.com/rangertaha/newspaper/store"
)

// grpcClient serves s over an in-memory connection.
func grpcClient(t *testing.T, s *Service) (pb.NewspaperServiceClient, healthpb.HealthClient) {
	t.Helper()
	lis := bufconn.Listen(1 << 20)
	srv := s.GRPCServer()
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		s.StopGRPC(ctx, srv)
	})
	conn, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return lis.DialContext(ctx) }),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return pb.NewNewspaperServiceClient(conn), healthpb.NewHealthClient(conn)
}

func code(err error) codes.Code { return status.Code(err) }

func TestGRPC(t *testing.T) {
	site := newFakeSite(t)
	cfg := testConfig(t, fmt.Sprintf("  - {name: fake, site: %q, schedule: '@yearly', only_homepage: true}", site.URL))
	cfg.APIToken = "s3cret" // for HTTP only: gRPC ignores it
	s, _ := newTestService(t, cfg)
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	watchInterval = 10 * time.Millisecond
	c, health := grpcClient(t, s)
	ctx := context.Background()

	if r, err := health.Check(ctx, &healthpb.HealthCheckRequest{Service: "newspaper.v1.NewspaperService"}); err != nil ||
		r.GetStatus() != healthpb.HealthCheckResponse_SERVING {
		t.Fatalf("health: %v %v", r, err)
	}

	// Fetch one article, then collect the rest of the site and watch the run.
	f, err := c.FetchArticle(ctx, &pb.FetchArticleRequest{Url: site.URL + goodPath, Nlp: proto.Bool(false)})
	if err != nil || f.GetArticle().GetId() == 0 || f.GetArticle().GetText() == "" {
		t.Fatalf("fetch: %v %v", f, err)
	}
	if _, err := c.FetchArticle(ctx, &pb.FetchArticleRequest{Url: "nope"}); code(err) != codes.InvalidArgument {
		t.Errorf("fetch bad URL: %v", err)
	}
	if _, err := c.FetchArticle(ctx, &pb.FetchArticleRequest{Url: site.URL + gonePath}); code(err) != codes.Unavailable {
		t.Errorf("fetch 404: %v", err)
	}

	col, err := c.Collect(ctx, &pb.CollectRequest{Source: &pb.CollectRequest_Site{Site: site.URL}, OnlyHomepage: true, Nlp: proto.Bool(false)})
	if err != nil || col.GetRun().GetId() == 0 {
		t.Fatalf("collect: %v %v", col, err)
	}
	stream, err := c.WatchRun(ctx, &pb.WatchRunRequest{Id: col.GetRun().GetId()})
	if err != nil {
		t.Fatal(err)
	}
	var last *pb.Run
	for {
		r, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		last = r.GetRun()
	}
	if last.GetFinishTime() == nil || last.GetFound() != 3 || last.GetNew() != 2 || last.GetSaved() != 1 {
		t.Errorf("watched run ended as %v", last)
	}
	if r, err := c.GetRun(ctx, &pb.GetRunRequest{Id: last.GetId()}); err != nil || r.GetRun().GetSaved() != 1 {
		t.Errorf("get run: %v %v", r, err)
	}
	for _, req := range []*pb.CollectRequest{
		{},
		{Source: &pb.CollectRequest_Gnews{Gnews: &pb.GNewsQuery{Topic: "WEATHER"}}},
		{Source: &pb.CollectRequest_Site{Site: "https://a.example"}, Limit: 9999},
	} {
		if _, err := c.Collect(ctx, req); code(err) != codes.InvalidArgument {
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
		if _, err := c.ListArticles(ctx, req); code(err) != codes.InvalidArgument {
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
		if code(err) != codes.NotFound {
			t.Errorf("missing article: %v", err)
		}
	}
	if _, err := c.GetArticle(ctx, &pb.GetArticleRequest{}); code(err) != codes.InvalidArgument {
		t.Errorf("id 0: %v", err)
	}
	if sites, err := c.ListSites(ctx, &pb.ListSitesRequest{}); err != nil || len(sites.GetSites()) != 1 || sites.GetSites()[0].GetArticles() != 2 {
		t.Errorf("sites: %v %v", sites, err)
	}
	if _, err := c.DeleteArticle(ctx, &pb.DeleteArticleRequest{Id: id}); err != nil {
		t.Errorf("delete: %v", err)
	}
	if _, err := c.DeleteArticle(ctx, &pb.DeleteArticleRequest{Id: id}); code(err) != codes.NotFound {
		t.Errorf("delete again: %v", err)
	}

	// Jobs, runs, failures.
	jobs, err := c.ListJobs(ctx, &pb.ListJobsRequest{})
	if err != nil || len(jobs.GetJobs()) != 1 || jobs.GetJobs()[0].GetNextRunTime() == nil || jobs.GetJobs()[0].GetKind() != "site" {
		t.Fatalf("jobs: %v %v", jobs, err)
	}
	site.slow = make(chan struct{})
	if _, err := c.RunJob(ctx, &pb.RunJobRequest{Name: "fake"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.RunJob(ctx, &pb.RunJobRequest{Name: "fake"}); code(err) != codes.FailedPrecondition {
		t.Errorf("run while running: %v", err)
	}
	close(site.slow)
	if _, err := c.RunJob(ctx, &pb.RunJobRequest{Name: "nope"}); code(err) != codes.NotFound {
		t.Errorf("unknown job: %v", err)
	}
	if runs, err := c.ListRuns(ctx, &pb.ListRunsRequest{Job: CollectJob}); err != nil || len(runs.GetRuns()) != 1 {
		t.Errorf("collect runs: %v %v", runs, err)
	}
	if _, err := c.ListRuns(ctx, &pb.ListRunsRequest{Job: "nope"}); code(err) != codes.NotFound {
		t.Errorf("runs of unknown job: %v", err)
	}
	if fl, err := c.ListFailures(ctx, &pb.ListFailuresRequest{}); err != nil || len(fl.GetFailures()) == 0 {
		t.Errorf("failures: %v %v", fl, err)
	}
	if _, err := c.WatchRun(ctx, &pb.WatchRunRequest{Id: 0}); err != nil {
		t.Errorf("watch is a stream; the error comes on Recv: %v", err)
	}
}

func TestGRPCWatchMissingRun(t *testing.T) {
	s, st := newTestService(t, testConfig(t, "  - {name: a, site: 'https://a.example', schedule: '@yearly'}"))
	c, _ := grpcClient(t, s)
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
	if _, err := stream.Recv(); code(err) != codes.NotFound {
		t.Errorf("watch missing run: %v", err)
	}
}

func TestCheckGRPCAddr(t *testing.T) {
	for addr, ok := range map[string]bool{
		"localhost:9090":                true,
		"127.0.0.1:9090":                true,
		"127.0.0.5:9090":                true,
		"[::1]:9090":                    true,
		"unix:/run/newspaper/grpc.sock": true,
		"unix:///tmp/n.sock":            true,
		"unix:":                         false,
		"0.0.0.0:9090":                  false,
		":9090":                         false,
		"[::]:9090":                     false,
		"192.168.1.10:9090":             false,
		"example.com:9090":              false,
		"localhost":                     false,
	} {
		if err := CheckGRPCAddr(addr); (err == nil) != ok {
			t.Errorf("CheckGRPCAddr(%q) = %v", addr, err)
		}
	}
	cfg := Defaults()
	cfg.Jobs = []Job{{Name: "a", Site: "https://a.example", Schedule: "@daily"}}
	cfg.GRPCListen = "0.0.0.0:9090"
	if err := cfg.validate(); !errors.Is(err, ErrNotLocal) {
		t.Errorf("validate public grpc_listen: %v", err)
	}
}

func TestLocalPeer(t *testing.T) {
	for _, tc := range []struct {
		addr net.Addr
		ok   bool
	}{
		{&net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 5000}, true},
		{&net.TCPAddr{IP: net.IPv6loopback, Port: 5000}, true},
		{&net.TCPAddr{IP: net.IPv4(10, 0, 0, 2), Port: 5000}, false},
		{&net.UnixAddr{Name: "@", Net: "unix"}, true},
		{nil, false},
	} {
		ctx := peer.NewContext(context.Background(), &peer.Peer{Addr: tc.addr})
		if got := localPeer(ctx); got != tc.ok {
			t.Errorf("localPeer(%v) = %v", tc.addr, got)
		}
		_, err := grpcLocalOnly(ctx, nil, nil, func(context.Context, any) (any, error) { return nil, nil })
		if (err == nil) != tc.ok || (err != nil && code(err) != codes.PermissionDenied) {
			t.Errorf("grpcLocalOnly(%v) = %v", tc.addr, err)
		}
	}
	if localPeer(context.Background()) {
		t.Error("no peer is local")
	}
}

func TestListenGRPCUnixSocket(t *testing.T) {
	s, _ := newTestService(t, testConfig(t, "  - {name: a, site: 'https://a.example', schedule: '@yearly'}"))
	path := filepath.Join(t.TempDir(), "run", "grpc.sock")
	lis, err := ListenGRPC("unix:" + path)
	if err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("socket mode: %v %v", fi.Mode(), err)
	}
	if _, err := ListenGRPC("unix:" + path); err == nil {
		t.Error("second server on a socket in use")
	}
	srv := s.GRPCServer()
	go func() { _ = srv.Serve(lis) }()
	conn, err := grpc.NewClient("unix:"+path, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pb.NewNewspaperServiceClient(conn).ListSites(context.Background(), &pb.ListSitesRequest{}); err != nil {
		t.Errorf("over the socket: %v", err)
	}
	_ = conn.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	s.StopGRPC(ctx, srv)
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("socket left behind: %v", err)
	}

	// A stale socket from a crash is replaced; another file is not.
	stale, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	stale.(*net.UnixListener).SetUnlinkOnClose(false)
	_ = stale.Close()
	if l, err := ListenGRPC("unix:" + path); err != nil {
		t.Errorf("stale socket: %v", err)
	} else {
		_ = l.Close()
	}
	file := filepath.Join(t.TempDir(), "notasocket")
	_ = os.WriteFile(file, nil, 0o600)
	if _, err := ListenGRPC("unix:" + file); err == nil {
		t.Error("replaced a regular file")
	}
	if _, err := ListenGRPC("0.0.0.0:0"); !errors.Is(err, ErrNotLocal) {
		t.Errorf("public address: %v", err)
	}
	if l, err := ListenGRPC("localhost:0"); err != nil || !l.Addr().(*net.TCPAddr).IP.IsLoopback() {
		t.Errorf("localhost: %v", err)
	} else {
		_ = l.Close()
	}
}
