// SPDX-License-Identifier: MIT

// Package client talks to a running newspaper serve over its gRPC API.
//
// The server only accepts clients on the same machine, over a Unix socket
// or a loopback address, and needs no credentials:
//
//	c, err := client.Dial("") // the default socket, or $NEWSPAPER_SERVER
//	if err != nil {
//		return err
//	}
//	defer c.Close()
//	for a, err := range c.Articles(ctx, client.ListOptions{Search: "heat pumps"}) {
//		if err != nil {
//			return err
//		}
//		fmt.Println(a.Title)
//	}
//
// Errors from the server can be checked with errors.Is against ErrNotFound,
// ErrInvalidArgument, ErrConflict and ErrUnavailable. RPC gives the
// generated stub for anything this package does not wrap.
package client

import (
	"context"
	"errors"
	"fmt"
	"io"
	"iter"
	"os"
	"strings"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	pb "github.com/rangertaha/newspaper/api/newspaper/v1"
	"github.com/rangertaha/newspaper/internal/paths"
)

// Errors that server errors match with errors.Is.
var (
	ErrNotFound        = errors.New("not found")
	ErrInvalidArgument = errors.New("invalid argument")
	ErrConflict        = errors.New("conflict")    // e.g. the job is already running
	ErrUnavailable     = errors.New("unavailable") // server down or shutting down, or a site failed
)

// Client is a connection to a newspaper server. It is safe for concurrent
// use.
type Client struct {
	conn   *grpc.ClientConn
	rpc    pb.NewspaperServiceClient
	health healthpb.HealthClient
	addr   string
}

// DefaultAddr is the address Dial("") uses: $NEWSPAPER_SERVER if set, else
// the default Unix socket of newspaper serve.
func DefaultAddr() (string, error) {
	if a := os.Getenv(paths.EnvServer); a != "" {
		return a, nil
	}
	sock, err := paths.DefaultSocket()
	if err != nil {
		return "", err
	}
	return "unix:" + sock, nil
}

// Dial connects to a server at addr: "unix:PATH" for a Unix socket, or
// "host:port". An empty addr means DefaultAddr. The connection is made
// lazily; call Ping to check the server is there. opts are passed to
// grpc.NewClient after the defaults.
func Dial(addr string, opts ...grpc.DialOption) (*Client, error) {
	if addr == "" {
		var err error
		if addr, err = DefaultAddr(); err != nil {
			return nil, err
		}
	}
	target := addr
	if path, ok := strings.CutPrefix(addr, "unix:"); ok && strings.HasPrefix(path, "/") && !strings.HasPrefix(path, "//") {
		target = "unix://" + path // gRPC's form for an absolute path: unix:///run/…
	}
	opts = append([]grpc.DialOption{
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(64 << 20)),
	}, opts...)
	conn, err := grpc.NewClient(target, opts...)
	if err != nil {
		return nil, fmt.Errorf("newspaper client: %w", err)
	}
	return &Client{conn: conn, rpc: pb.NewNewspaperServiceClient(conn), health: healthpb.NewHealthClient(conn), addr: addr}, nil
}

// Close closes the connection.
func (c *Client) Close() error { return c.conn.Close() }

// Addr is the address the client was dialled with.
func (c *Client) Addr() string { return c.addr }

// RPC is the generated gRPC client, for calls this package does not wrap.
func (c *Client) RPC() pb.NewspaperServiceClient { return c.rpc }

// Ping checks that the server is up and serving.
func (c *Client) Ping(ctx context.Context) error {
	r, err := c.health.Check(ctx, &healthpb.HealthCheckRequest{Service: pb.NewspaperService_ServiceDesc.ServiceName})
	if err != nil {
		return convert(err)
	}
	if r.GetStatus() != healthpb.HealthCheckResponse_SERVING {
		return fmt.Errorf("%w: %s", ErrUnavailable, r.GetStatus())
	}
	return nil
}

// convert maps a gRPC status to the package's errors, keeping the message.
func convert(err error) error {
	if err == nil {
		return nil
	}
	st, ok := status.FromError(err)
	if !ok {
		return err
	}
	var kind error
	switch st.Code() {
	case codes.NotFound:
		kind = ErrNotFound
	case codes.InvalidArgument:
		kind = ErrInvalidArgument
	case codes.FailedPrecondition, codes.AlreadyExists, codes.Aborted:
		kind = ErrConflict
	case codes.Unavailable:
		kind = ErrUnavailable
	case codes.Canceled:
		return fmt.Errorf("%w: %s", context.Canceled, st.Message())
	case codes.DeadlineExceeded:
		return fmt.Errorf("%w: %s", context.DeadlineExceeded, st.Message())
	default:
		return err
	}
	if st.Message() == kind.Error() {
		return kind
	}
	return fmt.Errorf("%w: %s", kind, st.Message())
}

// Article is a saved article.
type Article struct {
	ID           uint64
	URL          string
	CanonicalURL string
	Title        string
	Site         string
	Authors      []string
	Published    time.Time // zero if unknown
	Language     string
	Description  string
	Summary      string
	Keywords     []string
	Entities     []Entity
	TopImage     string
	WordCount    int
	Text         string // empty in lists unless ListOptions.Full
	Saved        time.Time
	Read         bool
	Starred      bool
}

// Entity is a named entity found in an article.
type Entity struct {
	Text  string
	Type  string // PERSON, ORG, LOCATION or MISC
	Count int
}

func toTime(t *timestamppb.Timestamp) time.Time {
	if t == nil {
		return time.Time{}
	}
	return t.AsTime()
}

func toTimePtr(t *timestamppb.Timestamp) *time.Time {
	if t == nil {
		return nil
	}
	v := t.AsTime()
	return &v
}

func toTimestamp(t time.Time) *timestamppb.Timestamp {
	if t.IsZero() {
		return nil
	}
	return timestamppb.New(t)
}

func fromArticle(a *pb.Article) Article {
	out := Article{
		ID: a.GetId(), URL: a.GetUrl(), CanonicalURL: a.GetCanonicalUrl(), Title: a.GetTitle(), Site: a.GetSite(),
		Authors: a.GetAuthors(), Published: toTime(a.GetPublishTime()), Language: a.GetLanguage(),
		Description: a.GetDescription(), Summary: a.GetSummary(), Keywords: a.GetKeywords(), TopImage: a.GetTopImage(),
		WordCount: int(a.GetWordCount()), Text: a.GetText(), Saved: toTime(a.GetSaveTime()),
		Read: a.GetRead(), Starred: a.GetStarred(),
	}
	for _, e := range a.GetEntities() {
		out.Entities = append(out.Entities, Entity{Text: e.GetText(), Type: e.GetType(), Count: int(e.GetCount())})
	}
	return out
}

// Order sorts a list of articles.
type Order int

const (
	ByPublished Order = iota // newest publish date first (the default)
	BySaved                  // most recently saved first
	ByTitle
)

// ListOptions selects and pages articles.
type ListOptions struct {
	Site        string // host, e.g. "example.com"
	Language    string
	Search      string // words that must all appear in the title or text
	Since       time.Time
	Until       time.Time
	UnreadOnly  bool
	StarredOnly bool
	Order       Order
	Full        bool   // include the text
	PageSize    int    // 1 to 500; 0 means 50
	PageToken   string // from a previous Page
}

// Page is one page of articles.
type Page struct {
	Articles      []Article
	NextPageToken string // empty on the last page
	Total         int64  // articles matching the filters, on every page
}

func (o ListOptions) request() *pb.ListArticlesRequest {
	req := &pb.ListArticlesRequest{
		Site: o.Site, Language: o.Language, Search: o.Search, Since: toTimestamp(o.Since), Until: toTimestamp(o.Until),
		UnreadOnly: o.UnreadOnly, StarredOnly: o.StarredOnly, PageSize: int32(min(max(o.PageSize, 0), 1<<20)),
		PageToken: o.PageToken, Order: pb.ArticleOrder_ARTICLE_ORDER_PUBLISHED,
	}
	switch o.Order {
	case BySaved:
		req.Order = pb.ArticleOrder_ARTICLE_ORDER_SAVED
	case ByTitle:
		req.Order = pb.ArticleOrder_ARTICLE_ORDER_TITLE
	}
	if o.Full {
		req.View = pb.ArticleView_ARTICLE_VIEW_FULL
	}
	return req
}

// ListArticles returns one page of articles.
func (c *Client) ListArticles(ctx context.Context, o ListOptions) (*Page, error) {
	r, err := c.rpc.ListArticles(ctx, o.request())
	if err != nil {
		return nil, convert(err)
	}
	p := &Page{NextPageToken: r.GetNextPageToken(), Total: r.GetTotalSize(), Articles: make([]Article, len(r.GetArticles()))}
	for i, a := range r.GetArticles() {
		p.Articles[i] = fromArticle(a)
	}
	return p, nil
}

// Articles yields every article matching o, fetching pages as it goes.
// It stops at the first error, which it yields.
func (c *Client) Articles(ctx context.Context, o ListOptions) iter.Seq2[Article, error] {
	return func(yield func(Article, error) bool) {
		for {
			p, err := c.ListArticles(ctx, o)
			if err != nil {
				yield(Article{}, err)
				return
			}
			for _, a := range p.Articles {
				if !yield(a, nil) {
					return
				}
			}
			if p.NextPageToken == "" {
				return
			}
			o.PageToken = p.NextPageToken
		}
	}
}

// Article returns one article with its text.
func (c *Client) Article(ctx context.Context, id uint64) (*Article, error) {
	r, err := c.rpc.GetArticle(ctx, &pb.GetArticleRequest{Id: id})
	if err != nil {
		return nil, convert(err)
	}
	a := fromArticle(r.GetArticle())
	return &a, nil
}

// SetFlags sets an article's read and starred flags; nil leaves one as it
// is. It returns the article without its text.
func (c *Client) SetFlags(ctx context.Context, id uint64, read, starred *bool) (*Article, error) {
	r, err := c.rpc.UpdateArticle(ctx, &pb.UpdateArticleRequest{Id: id, Read: read, Starred: starred})
	if err != nil {
		return nil, convert(err)
	}
	a := fromArticle(r.GetArticle())
	return &a, nil
}

// DeleteArticle deletes an article.
func (c *Client) DeleteArticle(ctx context.Context, id uint64) error {
	_, err := c.rpc.DeleteArticle(ctx, &pb.DeleteArticleRequest{Id: id})
	return convert(err)
}

// Fetch downloads, parses and saves one article; nlp adds keywords, a
// summary and entities.
func (c *Client) Fetch(ctx context.Context, url string, nlp bool) (*Article, error) {
	r, err := c.rpc.FetchArticle(ctx, &pb.FetchArticleRequest{Url: url, Nlp: &nlp})
	if err != nil {
		return nil, convert(err)
	}
	a := fromArticle(r.GetArticle())
	return &a, nil
}

// Site counts the saved articles from one host.
type Site struct {
	Site     string
	Articles int64
	Unread   int64
	Latest   time.Time
}

// Sites counts the saved articles per site.
func (c *Client) Sites(ctx context.Context) ([]Site, error) {
	r, err := c.rpc.ListSites(ctx, &pb.ListSitesRequest{})
	if err != nil {
		return nil, convert(err)
	}
	out := make([]Site, len(r.GetSites()))
	for i, s := range r.GetSites() {
		out[i] = Site{Site: s.GetSite(), Articles: s.GetArticles(), Unread: s.GetUnread(), Latest: toTime(s.GetLatestTime())}
	}
	return out, nil
}

// Run is one run of a job or collection.
type Run struct {
	ID       uint64
	Job      string
	Trigger  string // "schedule", "api" or "once"
	Started  time.Time
	Finished *time.Time // nil while it runs
	Found    int        // URLs discovered
	New      int        // of those, not saved before
	Saved    int
	Failed   int
	Skipped  int
	Error    string
}

// Done reports whether the run has finished.
func (r *Run) Done() bool { return r.Finished != nil }

func fromRun(r *pb.Run) *Run {
	if r == nil {
		return nil
	}
	return &Run{
		ID: r.GetId(), Job: r.GetJob(), Trigger: r.GetTrigger(), Started: toTime(r.GetStartTime()),
		Finished: toTimePtr(r.GetFinishTime()), Found: int(r.GetFound()), New: int(r.GetNew()),
		Saved: int(r.GetSaved()), Failed: int(r.GetFailed()), Skipped: int(r.GetSkipped()), Error: r.GetError(),
	}
}

// Job is a configured, scheduled job.
type Job struct {
	Name         string
	Kind         string // "site" or "gnews"
	Target       string
	Schedule     string
	Running      bool
	RunningSince *time.Time
	NextRun      *time.Time
	LastRun      *Run
}

// Jobs returns the configured jobs.
func (c *Client) Jobs(ctx context.Context) ([]Job, error) {
	r, err := c.rpc.ListJobs(ctx, &pb.ListJobsRequest{})
	if err != nil {
		return nil, convert(err)
	}
	out := make([]Job, len(r.GetJobs()))
	for i, j := range r.GetJobs() {
		out[i] = Job{Name: j.GetName(), Kind: j.GetKind(), Target: j.GetTarget(), Schedule: j.GetSchedule(),
			Running: j.GetRunning(), RunningSince: toTimePtr(j.GetRunningSinceTime()),
			NextRun: toTimePtr(j.GetNextRunTime()), LastRun: fromRun(j.GetLastRun())}
	}
	return out, nil
}

// RunJob starts a configured job now. It returns ErrConflict if the job is
// already running.
func (c *Client) RunJob(ctx context.Context, name string) error {
	_, err := c.rpc.RunJob(ctx, &pb.RunJobRequest{Name: name})
	return convert(err)
}

// Runs returns a job's last n runs, newest first; n of 0 means 20. The
// one-off collections are the job "collect".
func (c *Client) Runs(ctx context.Context, job string, n int) ([]Run, error) {
	r, err := c.rpc.ListRuns(ctx, &pb.ListRunsRequest{Job: job, PageSize: int32(min(max(n, 0), 1<<20))})
	if err != nil {
		return nil, convert(err)
	}
	out := make([]Run, len(r.GetRuns()))
	for i, run := range r.GetRuns() {
		out[i] = *fromRun(run)
	}
	return out, nil
}

// GNewsQuery selects Google News results, as the gnews command does.
type GNewsQuery struct {
	Keyword         string
	Topic           string
	Location        string
	Site            string
	Country         string
	Language        string
	Period          string // e.g. "1d", "7d"
	MaxResults      int
	ExcludeWebsites []string
}

// CollectRequest is a one-off collection: set Site or GNews.
type CollectRequest struct {
	Site         string
	GNews        *GNewsQuery
	OnlyHomepage bool
	OnlyInPath   bool
	Language     string
	NoNLP        bool // skip keywords, summary and entities
	Limit        int  // new articles to save, 1 to 500; 0 means 50
}

// Collect starts a collection and returns its run at once; follow it with
// Watch or Wait.
func (c *Client) Collect(ctx context.Context, req CollectRequest) (*Run, error) {
	nlp := !req.NoNLP
	in := &pb.CollectRequest{OnlyHomepage: req.OnlyHomepage, OnlyInPath: req.OnlyInPath, Language: req.Language,
		Nlp: &nlp, Limit: int32(min(max(req.Limit, -1), 1<<20))}
	switch {
	case req.Site != "" && req.GNews != nil:
		return nil, fmt.Errorf("%w: set Site or GNews, not both", ErrInvalidArgument)
	case req.Site != "":
		in.Source = &pb.CollectRequest_Site{Site: req.Site}
	case req.GNews != nil:
		q := req.GNews
		in.Source = &pb.CollectRequest_Gnews{Gnews: &pb.GNewsQuery{Keyword: q.Keyword, Topic: q.Topic, Location: q.Location,
			Site: q.Site, Country: q.Country, Language: q.Language, Period: q.Period,
			MaxResults: int32(min(max(q.MaxResults, 0), 1<<20)), ExcludeWebsites: q.ExcludeWebsites}}
	}
	r, err := c.rpc.Collect(ctx, in)
	if err != nil {
		return nil, convert(err)
	}
	return fromRun(r.GetRun()), nil
}

// Run returns one run.
func (c *Client) Run(ctx context.Context, id uint64) (*Run, error) {
	r, err := c.rpc.GetRun(ctx, &pb.GetRunRequest{Id: id})
	if err != nil {
		return nil, convert(err)
	}
	return fromRun(r.GetRun()), nil
}

// Watch yields a run each time its counts change, until it finishes. It
// stops at the first error, which it yields.
func (c *Client) Watch(ctx context.Context, id uint64) iter.Seq2[*Run, error] {
	return func(yield func(*Run, error) bool) {
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		stream, err := c.rpc.WatchRun(ctx, &pb.WatchRunRequest{Id: id})
		if err != nil {
			yield(nil, convert(err))
			return
		}
		for {
			r, err := stream.Recv()
			if err != nil {
				if !errors.Is(err, io.EOF) {
					yield(nil, convert(err))
				}
				return
			}
			if !yield(fromRun(r.GetRun()), nil) {
				return
			}
		}
	}
}

// Wait blocks until a run finishes and returns it.
func (c *Client) Wait(ctx context.Context, id uint64) (*Run, error) {
	var last *Run
	for r, err := range c.Watch(ctx, id) {
		if err != nil {
			return last, err
		}
		last = r
	}
	if last == nil || !last.Done() {
		return last, fmt.Errorf("%w: run %d ended without finishing", ErrUnavailable, id)
	}
	return last, nil
}

// Failure is a URL that could not be saved.
type Failure struct {
	URL         string
	Host        string
	Job         string
	Attempts    int
	Cause       string // blocked, http_404, not_article, timeout, …
	LastError   string
	NextAttempt time.Time
	GaveUp      bool
}

// Failures returns up to n failed URLs; n of 0 means 100.
func (c *Client) Failures(ctx context.Context, n int) ([]Failure, error) {
	r, err := c.rpc.ListFailures(ctx, &pb.ListFailuresRequest{PageSize: int32(min(max(n, 0), 1<<20))})
	if err != nil {
		return nil, convert(err)
	}
	out := make([]Failure, len(r.GetFailures()))
	for i, f := range r.GetFailures() {
		out[i] = Failure{URL: f.GetUrl(), Host: f.GetHost(), Job: f.GetJob(), Attempts: int(f.GetAttempts()),
			Cause: f.GetCause(), LastError: f.GetLastError(), NextAttempt: toTime(f.GetNextAttemptTime()), GaveUp: f.GetGaveUp()}
	}
	return out, nil
}
