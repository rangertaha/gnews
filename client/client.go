// SPDX-License-Identifier: MIT

// Package client talks to newspaper servers (gnews server): over gRPC on
// a server's local Unix socket, or over HTTP with JSON bodies to a server
// elsewhere.
//
// The servers a user reads from are listed in the client configuration,
// client.yaml in the user's config directory, which LoadConfig creates on
// first use:
//
//	cfg, err := client.LoadConfig("")
//	if err != nil {
//		return err
//	}
//	srv, err := cfg.Server("") // the default: $NEWSPAPER_SERVER, else the first
//	if err != nil {
//		return err
//	}
//	c, err := client.New(srv.URL)
//	if err != nil {
//		return err
//	}
//	for a, err := range c.Articles(ctx, client.ListOptions{Search: "heat pumps"}) {
//		if err != nil {
//			return err
//		}
//		fmt.Println(a.Title)
//	}
//
// A server is "unix:PATH" (gRPC, protobuf), "http://host:port" or
// "https://host" (JSON), or "local" for the service on this machine. There
// is no authentication. Errors from a server can be checked with
// errors.Is against ErrNotFound, ErrInvalidArgument, ErrConflict and
// ErrUnavailable. RPC gives the generated client for anything this package
// does not wrap.
package client

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	pb "github.com/rangertaha/newspaper/api/newspaper/v1"
	"github.com/rangertaha/newspaper/api/newspaper/v1/newspaperv1connect"
	"github.com/rangertaha/newspaper/internal/paths"
)

// Errors that server errors match with errors.Is.
var (
	ErrNotFound        = errors.New("not found")
	ErrInvalidArgument = errors.New("invalid argument")
	ErrConflict        = errors.New("conflict")    // e.g. the job is already running
	ErrUnavailable     = errors.New("unavailable") // server down or shutting down, or a site failed
)

// Client is a connection to one newspaper server. It is safe for
// concurrent use.
type Client struct {
	http   *http.Client
	rpc    newspaperv1connect.NewspaperServiceClient
	base   string // HTTP base URL; http://localhost for a socket
	target string
}

// New returns a client for the server at target: "unix:PATH" for a local
// server's socket, spoken to with gRPC; "http://host:port" or
// "https://host" for a server elsewhere, spoken to with JSON over HTTP; or
// "local" for LocalSocket. It does not connect until the first call; Ping
// checks the server is there.
func New(target string) (*Client, error) {
	if target == "local" {
		target = "unix:" + LocalSocket()
	}
	if path, ok := strings.CutPrefix(target, "unix:"); ok {
		path = strings.TrimPrefix(path, "//")
		if !filepath.IsAbs(path) {
			return nil, fmt.Errorf("%w: server %q: want unix:/absolute/path", ErrInvalidArgument, target)
		}
		tr := &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				var d net.Dialer
				return d.DialContext(ctx, "unix", path)
			},
			Protocols: new(http.Protocols),
		}
		tr.Protocols.SetUnencryptedHTTP2(true) // gRPC needs HTTP/2
		h := &http.Client{Transport: tr}
		const base = "http://localhost"
		return &Client{http: h, base: base, target: "unix:" + path,
			rpc: newspaperv1connect.NewNewspaperServiceClient(h, base, connect.WithGRPC())}, nil
	}
	u, err := url.Parse(strings.TrimRight(target, "/"))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("%w: server %q: want unix:PATH, http://host:port or https://host", ErrInvalidArgument, target)
	}
	h := &http.Client{Transport: http.DefaultTransport.(*http.Transport).Clone()}
	base := u.String()
	return &Client{http: h, base: base, target: base,
		// JSON over the network, gzipped both ways above compressMin: article
		// text and lists shrink 4-8 times. (The local socket sends protobuf
		// uncompressed: no network to save, and gzip would cost CPU.)
		rpc: newspaperv1connect.NewNewspaperServiceClient(h, base, connect.WithProtoJSON(),
			connect.WithSendGzip(), connect.WithCompressMinBytes(compressMin))}, nil
}

// compressMin is the smallest message sent gzipped over the network:
// smaller ones barely shrink.
const compressMin = 1024

// LocalSocket is the socket of the newspaper service on this machine: the
// user's own service if its socket exists, else the system service's.
func LocalSocket() string {
	user, err := paths.DefaultSocket()
	if err == nil {
		if fi, err := os.Stat(user); err == nil && fi.Mode()&os.ModeSocket != 0 {
			return user
		}
	}
	if fi, err := os.Stat(paths.SystemSocket); err == nil && fi.Mode()&os.ModeSocket != 0 {
		return paths.SystemSocket
	}
	if user != "" {
		return user
	}
	return paths.SystemSocket
}

// Close releases idle connections.
func (c *Client) Close() error {
	c.http.CloseIdleConnections()
	return nil
}

// Target is the server: "unix:PATH" or its base URL.
func (c *Client) Target() string { return c.target }

// RPC is the generated client, for calls this package does not wrap.
func (c *Client) RPC() newspaperv1connect.NewspaperServiceClient { return c.rpc }

// Ping checks that the server is up and its database answers.
func (c *Client) Ping(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/readyz", nil)
	if err != nil {
		return err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err // "dial unix …: connect: …", without the made-up URL
		}
		return fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%w: %s: %s", ErrUnavailable, c.target, resp.Status)
	}
	return nil
}

// convert maps a Connect error to the package's errors, keeping the
// message.
func convert(err error) error {
	if err == nil {
		return nil
	}
	var ce *connect.Error
	if !errors.As(err, &ce) {
		return err
	}
	var kind error
	switch ce.Code() {
	case connect.CodeNotFound:
		kind = ErrNotFound
	case connect.CodeInvalidArgument:
		kind = ErrInvalidArgument
	case connect.CodeFailedPrecondition, connect.CodeAlreadyExists, connect.CodeAborted:
		kind = ErrConflict
	case connect.CodeUnavailable:
		kind = ErrUnavailable
	case connect.CodeCanceled:
		return fmt.Errorf("%w: %s", context.Canceled, ce.Message())
	case connect.CodeDeadlineExceeded:
		return fmt.Errorf("%w: %s", context.DeadlineExceeded, ce.Message())
	default:
		return err
	}
	if ce.Message() == "" || ce.Message() == kind.Error() {
		return kind
	}
	return fmt.Errorf("%w: %s", kind, ce.Message())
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
	Watches      []string // the server's watches that matched it
}

// Entity is a named entity found in an article.
type Entity struct {
	Text  string
	Type  string // PERSON, ORG, LOCATION, EVENT or MISC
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
		Read: a.GetRead(), Starred: a.GetStarred(), Watches: a.GetWatches(),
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
	Search      string // words that must all appear in the title, description or keywords
	Since       time.Time
	Until       time.Time
	UnreadOnly  bool
	StarredOnly bool
	Watch       string // only articles this watch matched
	// Entity: only articles mentioning this named entity: a name, an alias
	// or "TYPE:name" (PERSON, ORG, LOCATION, EVENT, MISC), case ignored.
	Entity     string
	EntityType string // narrows Entity to PERSON, ORG, LOCATION, EVENT or MISC
	Order      Order
	Full       bool   // include the text
	PageSize   int    // 1 to 500; 0 means 50
	PageToken  string // from a previous Page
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
		PageToken: o.PageToken, Order: pb.ArticleOrder_ARTICLE_ORDER_PUBLISHED, Watch: o.Watch,
		Entity: o.Entity, EntityType: o.EntityType,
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

// ArticleByURL returns the article saved from rawURL, or whose canonical
// URL it is, with its text.
func (c *Client) ArticleByURL(ctx context.Context, rawURL string) (*Article, error) {
	if strings.TrimSpace(rawURL) == "" {
		return nil, fmt.Errorf("%w: no URL", ErrInvalidArgument)
	}
	r, err := c.rpc.GetArticle(ctx, &pb.GetArticleRequest{Url: rawURL})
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

// CollectRequest is a one-off crawl of a news site.
type CollectRequest struct {
	Site         string
	OnlyHomepage bool
	OnlyInPath   bool
	Language     string
	NoNLP        bool // skip keywords, summary and entities
	Limit        int  // new articles to save, 1 to 500; 0 means 50
}

// Collect starts crawling a site and returns its run at once; follow it
// with Watch or Wait.
func (c *Client) Collect(ctx context.Context, req CollectRequest) (*Run, error) {
	nlp := !req.NoNLP
	r, err := c.rpc.Collect(ctx, &pb.CollectRequest{Site: req.Site, OnlyHomepage: req.OnlyHomepage, OnlyInPath: req.OnlyInPath,
		Language: req.Language, Nlp: &nlp, Limit: int32(min(max(req.Limit, -1), 1<<20))})
	if err != nil {
		return nil, convert(err)
	}
	return fromRun(r.GetRun()), nil
}

// ArticleLink is an article to send to a server.
type ArticleLink struct {
	Title        string
	URL          string
	Published    time.Time
	Publisher    string
	PublisherURL string // the publisher's home page; the article's site if empty
	Country      string
	Language     string
}

// Added is what a server did with the articles sent to it.
type Added struct {
	Sources    []Source // the news sources they come from
	NewSources int      // sources seen for the first time
	Activated  int      // candidates made active, so crawled
	Run        *Run     // the run saving the articles; follow it with Watch
}

// AddArticles sends articles to the server, which saves them in the
// background and records each one's site as a news source to crawl. query
// says what found them, e.g. "tui: add".
func (c *Client) AddArticles(ctx context.Context, query string, links []ArticleLink, noNLP bool) (*Added, error) {
	nlp := !noNLP
	in := &pb.AddArticlesRequest{Query: query, Nlp: &nlp, Articles: make([]*pb.ArticleLink, len(links))}
	for i, l := range links {
		in.Articles[i] = &pb.ArticleLink{Title: l.Title, Url: l.URL, Publisher: l.Publisher, PublisherUrl: l.PublisherURL,
			Country: l.Country, Language: l.Language}
		if !l.Published.IsZero() {
			in.Articles[i].PublishTime = timestamppb.New(l.Published)
		}
	}
	r, err := c.rpc.AddArticles(ctx, in)
	if err != nil {
		return nil, convert(err)
	}
	out := &Added{NewSources: int(r.GetNewSources()), Activated: int(r.GetActivated()), Run: fromRun(r.GetRun())}
	for _, s := range r.GetSources() {
		out.Sources = append(out.Sources, fromSource(s))
	}
	return out, nil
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
		defer func() { _ = stream.Close() }()
		for stream.Receive() {
			if !yield(fromRun(stream.Msg().GetRun()), nil) {
				return
			}
		}
		if err := stream.Err(); err != nil {
			yield(nil, convert(err))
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

// Source statuses.
const (
	SourceCandidate = "candidate" // sent by clients, not crawled until approved
	SourceActive    = "active"    // crawled on the server's schedule
	SourcePaused    = "paused"    // not crawled for now
	SourceRejected  = "rejected"  // never made active by articles sent
)

var sourceStatuses = map[string]pb.SourceStatus{
	SourceCandidate: pb.SourceStatus_SOURCE_STATUS_CANDIDATE,
	SourceActive:    pb.SourceStatus_SOURCE_STATUS_ACTIVE,
	SourcePaused:    pb.SourceStatus_SOURCE_STATUS_PAUSED,
	SourceRejected:  pb.SourceStatus_SOURCE_STATUS_REJECTED,
}

// Source is a news site a server knows and, while active, crawls.
type Source struct {
	Domain    string // without "www.": its key
	URL       string // home page
	Name      string
	Status    string // SourceCandidate, SourceActive, ...
	Origin    string // "client", "manual" or "job"
	Sent      int    // distinct articles clients sent from it
	Saved     int64  // articles saved from it
	Queries   []string
	Country   string
	FirstSeen time.Time
	LastSeen  time.Time
	LastCrawl time.Time
	LastError string
	// Schedule is its own cron schedule; "" for the server's shared one.
	Schedule string
	// Matches is the saved articles from it that a watch matched.
	Matches   int
	LastMatch time.Time
	// Its ranking: the server crawls the highest Score first.
	Score           float64
	Crawls          int
	SavedPerCrawl   float64
	MatchedPerCrawl float64
	Reliability     float64 // share of crawls that worked
	// Reason says why a rejected source was rejected.
	Reason string
	// What the last crawl learned.
	Brand       string
	Description string
	Favicon     string
	LogoURL     string
	Categories  []string
	Feeds       []string
}

func fromSource(s *pb.Source) Source {
	out := Source{Domain: s.GetDomain(), URL: s.GetUrl(), Name: s.GetName(), Origin: s.GetOrigin(),
		Sent: int(s.GetSentArticles()), Saved: s.GetSavedArticles(), Queries: s.GetQueries(), Country: s.GetCountry(),
		FirstSeen: toTime(s.GetFirstSeenTime()), LastSeen: toTime(s.GetLastSeenTime()), LastCrawl: toTime(s.GetLastCrawlTime()),
		LastError: s.GetLastError(), Brand: s.GetBrand(), Description: s.GetDescription(), Favicon: s.GetFavicon(),
		LogoURL: s.GetLogoUrl(), Categories: s.GetCategories(), Feeds: s.GetFeeds(), Schedule: s.GetSchedule(),
		Matches: int(s.GetWatchMatches()), LastMatch: toTime(s.GetLastMatchTime()), Reason: s.GetReason(),
		Score: s.GetScore(), Crawls: int(s.GetCrawls()), SavedPerCrawl: s.GetSavedPerCrawl(),
		MatchedPerCrawl: s.GetMatchedPerCrawl(), Reliability: s.GetReliability()}
	for k, v := range sourceStatuses {
		if v == s.GetStatus() {
			out.Status = k
		}
	}
	return out
}

// Sources returns the server's news sources with the given status, or all
// with "".
func (c *Client) Sources(ctx context.Context, status string) ([]Source, error) {
	in := &pb.ListSourcesRequest{}
	if status != "" {
		st, ok := sourceStatuses[status]
		if !ok {
			return nil, fmt.Errorf("%w: unknown status %q", ErrInvalidArgument, status)
		}
		in.Status = st
	}
	r, err := c.rpc.ListSources(ctx, in)
	if err != nil {
		return nil, convert(err)
	}
	out := make([]Source, len(r.GetSources()))
	for i, s := range r.GetSources() {
		out[i] = fromSource(s)
	}
	return out, nil
}

// SourceOptions are the optional settings of a source added with
// AddSource.
type SourceOptions struct {
	Name string
	// Schedule is its own cron schedule, e.g. "@hourly" or "*/30 * * * *";
	// "" for the server's shared sources schedule.
	Schedule string
}

// AddSource adds a news source to crawl, from its home page, any URL on
// it, or its domain; a known one is made active.
func (c *Client) AddSource(ctx context.Context, url string, opts SourceOptions) (*Source, error) {
	r, err := c.rpc.AddSource(ctx, &pb.AddSourceRequest{Url: url, Name: opts.Name, Schedule: opts.Schedule})
	if err != nil {
		return nil, convert(err)
	}
	s := fromSource(r.GetSource())
	return &s, nil
}

// SourceSeed is one site of a list to import.
type SourceSeed struct {
	URL     string // home page, any URL on it, or its domain
	Name    string
	Country string // ISO 3166-1 alpha-2, if known
}

// ImportResult counts what an import did.
type ImportResult struct {
	Added, Existing, Invalid int
}

// ImportSources adds a list of news sites as candidates (listed, not
// crawled until approved), in batches of 2,000; known sites are left as
// they are.
func (c *Client) ImportSources(ctx context.Context, seeds []SourceSeed, approve bool) (ImportResult, error) {
	var res ImportResult
	for i := 0; i < len(seeds); i += 2000 {
		batch := seeds[i:min(i+2000, len(seeds))]
		req := &pb.ImportSourcesRequest{Sources: make([]*pb.SourceSeed, 0, len(batch)), Approve: approve}
		for _, s := range batch {
			req.Sources = append(req.Sources, &pb.SourceSeed{Url: s.URL, Name: s.Name, Country: s.Country})
		}
		r, err := c.rpc.ImportSources(ctx, req)
		if err != nil {
			return res, convert(err)
		}
		res.Added += int(r.GetAdded())
		res.Existing += int(r.GetExisting())
		res.Invalid += int(r.GetInvalid())
	}
	return res, nil
}

// SetSourceStatus approves, pauses or rejects a source.
func (c *Client) SetSourceStatus(ctx context.Context, domain, status string) (*Source, error) {
	st, ok := sourceStatuses[status]
	if !ok {
		return nil, fmt.Errorf("%w: status must be candidate, active, paused or rejected", ErrInvalidArgument)
	}
	r, err := c.rpc.UpdateSource(ctx, &pb.UpdateSourceRequest{Domain: domain, Status: st})
	if err != nil {
		return nil, convert(err)
	}
	s := fromSource(r.GetSource())
	return &s, nil
}

// RejectSource marks a site not valid (not news, gone, spam): the server
// keeps it with the reason, stops crawling it and checking its feeds, and
// adds it again from no import, article or feed until SetSourceStatus
// makes it active. An unknown site is added rejected. With purge its
// saved articles are deleted; it returns how many.
func (c *Client) RejectSource(ctx context.Context, domain, reason string, purge bool) (*Source, int, error) {
	r, err := c.rpc.RejectSource(ctx, &pb.RejectSourceRequest{Domain: domain, Reason: reason, Purge: purge})
	if err != nil {
		return nil, 0, convert(err)
	}
	s := fromSource(r.GetSource())
	return &s, int(r.GetPurged()), nil
}

// SetSourceSchedule gives a source its own cron schedule, or with "" puts
// it back on the server's shared one.
func (c *Client) SetSourceSchedule(ctx context.Context, domain, schedule string) (*Source, error) {
	r, err := c.rpc.UpdateSource(ctx, &pb.UpdateSourceRequest{Domain: domain, Schedule: &schedule})
	if err != nil {
		return nil, convert(err)
	}
	s := fromSource(r.GetSource())
	return &s, nil
}

// RemoveSource forgets a source; its saved articles stay.
func (c *Client) RemoveSource(ctx context.Context, domain string) error {
	if _, err := c.rpc.DeleteSource(ctx, &pb.DeleteSourceRequest{Domain: domain}); err != nil {
		return convert(err)
	}
	return nil
}

// Watch is what a user wants a server to follow: keywords, a regular
// expression, IPTC Media Topics and named entities. The server matches its
// saved articles against it, notifies the matches, and crawls toward it.
type Watch struct {
	Name     string
	Keywords []string
	Regex    string
	// Topics are IPTC Media Topic codes or labels ("election"); each
	// matches its narrower topics too.
	Topics []string
	// Entities are named entities: "Name" or "TYPE:Name" (PERSON, ORG,
	// LOCATION, EVENT, MISC).
	Entities  []string
	In        []string // title, summary, keywords, text
	Sites     []string
	Notify    bool
	Origin    string // "config" (the server's file, read-only) or "client"
	Matches   int64
	LastMatch time.Time
}

func watchProto(w Watch) *pb.Watch {
	return &pb.Watch{Name: w.Name, Keywords: w.Keywords, Regex: w.Regex, Topics: w.Topics, Entities: w.Entities,
		In: w.In, Sites: w.Sites, Notify: w.Notify}
}

func fromWatch(w *pb.Watch) Watch {
	return Watch{Name: w.GetName(), Keywords: w.GetKeywords(), Regex: w.GetRegex(), Topics: w.GetTopics(),
		Entities: w.GetEntities(), In: w.GetIn(), Sites: w.GetSites(), Notify: w.GetNotify(), Origin: w.GetOrigin(),
		Matches: w.GetMatches(), LastMatch: toTime(w.GetLastMatchTime())}
}

// AddWatch adds a watch to the server; it takes effect at once. ErrConflict
// if the name is taken.
func (c *Client) AddWatch(ctx context.Context, w Watch) (Watch, error) {
	r, err := c.rpc.AddWatch(ctx, &pb.AddWatchRequest{Watch: watchProto(w)})
	if err != nil {
		return Watch{}, convert(err)
	}
	return fromWatch(r.GetWatch()), nil
}

// UpdateWatch replaces a watch added from a client.
func (c *Client) UpdateWatch(ctx context.Context, w Watch) (Watch, error) {
	r, err := c.rpc.UpdateWatch(ctx, &pb.UpdateWatchRequest{Watch: watchProto(w)})
	if err != nil {
		return Watch{}, convert(err)
	}
	return fromWatch(r.GetWatch()), nil
}

// RemoveWatch removes a watch added from a client; its matches stay.
func (c *Client) RemoveWatch(ctx context.Context, name string) error {
	if _, err := c.rpc.DeleteWatch(ctx, &pb.DeleteWatchRequest{Name: name}); err != nil {
		return convert(err)
	}
	return nil
}

// Watches returns the server's watches and how many articles each matched.
func (c *Client) Watches(ctx context.Context) ([]Watch, error) {
	r, err := c.rpc.ListWatches(ctx, &pb.ListWatchesRequest{})
	if err != nil {
		return nil, convert(err)
	}
	out := make([]Watch, len(r.GetWatches()))
	for i, w := range r.GetWatches() {
		out[i] = fromWatch(w)
	}
	return out, nil
}

// ServerConfig is a server's configuration: its file (the defaults), the
// settings clients changed on top of it, and the result.
type ServerConfig struct {
	File      string
	FileYAML  string
	Overrides []ConfigOverride
	Effective string   // the file with the overrides applied, as YAML
	Restart   []string // changed settings that wait for the next start
}

// ConfigOverride is one setting a client changed: a dotted path and its
// YAML value.
type ConfigOverride struct {
	Path    string
	Value   string
	Updated time.Time
}

func fromServerConfig(c *pb.ServerConfig) ServerConfig {
	out := ServerConfig{File: c.GetFile(), FileYAML: c.GetFileYaml(), Effective: c.GetEffectiveYaml(), Restart: c.GetRestart()}
	for _, o := range c.GetOverrides() {
		out.Overrides = append(out.Overrides, ConfigOverride{Path: o.GetPath(), Value: o.GetValue(), Updated: toTime(o.GetUpdateTime())})
	}
	return out
}

// Config returns the server's configuration.
func (c *Client) Config(ctx context.Context) (ServerConfig, error) {
	r, err := c.rpc.GetConfig(ctx, &pb.GetConfigRequest{})
	if err != nil {
		return ServerConfig{}, convert(err)
	}
	return fromServerConfig(r.GetConfig()), nil
}

// UpdateConfig changes settings of the running server (path: YAML value,
// e.g. "politeness.delay": "2s") and brings those in reset back to the
// file's value. Nothing changes on an error.
func (c *Client) UpdateConfig(ctx context.Context, set map[string]string, reset []string) (ServerConfig, error) {
	r, err := c.rpc.UpdateConfig(ctx, &pb.UpdateConfigRequest{Set: set, ResetPaths: reset})
	if err != nil {
		return ServerConfig{}, convert(err)
	}
	return fromServerConfig(r.GetConfig()), nil
}
