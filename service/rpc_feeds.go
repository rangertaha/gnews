// SPDX-License-Identifier: MIT

package service

import (
	"context"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/durationpb"

	pb "github.com/rangertaha/newspaper/api/newspaper/v1"
	"github.com/rangertaha/newspaper/store"
)

var feedStatuses = map[pb.FeedStatus]string{
	pb.FeedStatus_FEED_STATUS_ACTIVE: store.FeedActive,
	pb.FeedStatus_FEED_STATUS_PAUSED: store.FeedPaused,
	pb.FeedStatus_FEED_STATUS_FAILED: store.FeedFailed,
}

func feedProto(f *store.Feed) *pb.Feed {
	st := pb.FeedStatus_FEED_STATUS_UNSPECIFIED
	for k, v := range feedStatuses {
		if v == f.Status {
			st = k
		}
	}
	out := &pb.Feed{
		Id: int64(f.ID), Url: f.URL, Domain: f.Domain, Title: f.Title, Kind: f.Kind, Status: st, Origin: f.Origin,
		Schedule: f.Schedule, NextCheckTime: ts(f.NextCheck), LastCheckTime: tsp(f.LastCheck), LastNewTime: tsp(f.LastNew),
		Checks: int32(f.Checks), Items: int32(f.Items), Failures: int32(f.Failures), LastError: f.LastError, //nolint:gosec // small counts
	}
	if f.Interval > 0 {
		out.Interval = durationpb.New(f.Interval)
	}
	return out
}

func (g *rpcAPI) ListFeeds(_ context.Context, req *pb.ListFeedsRequest) (*pb.ListFeedsResponse, error) {
	status := ""
	if req.GetStatus() != pb.FeedStatus_FEED_STATUS_UNSPECIFIED {
		var ok bool
		if status, ok = feedStatuses[req.GetStatus()]; !ok {
			return nil, newError(connect.CodeInvalidArgument, "unknown status")
		}
	}
	feeds, err := g.s.store.ListFeeds(req.GetDomain(), status)
	if err != nil {
		return nil, g.rpcError(err)
	}
	out := &pb.ListFeedsResponse{}
	for i := range feeds {
		out.Feeds = append(out.Feeds, feedProto(&feeds[i]))
	}
	return out, nil
}

func (g *rpcAPI) AddFeed(ctx context.Context, req *pb.AddFeedRequest) (*pb.AddFeedResponse, error) {
	f, err := g.s.AddFeed(ctx, req.GetUrl(), req.GetSchedule())
	if err != nil {
		return nil, g.rpcError(err)
	}
	return &pb.AddFeedResponse{Feed: feedProto(f)}, nil
}

func (g *rpcAPI) UpdateFeed(_ context.Context, req *pb.UpdateFeedRequest) (*pb.UpdateFeedResponse, error) {
	var status *string
	switch req.GetStatus() {
	case pb.FeedStatus_FEED_STATUS_UNSPECIFIED:
	case pb.FeedStatus_FEED_STATUS_ACTIVE, pb.FeedStatus_FEED_STATUS_PAUSED:
		st := feedStatuses[req.GetStatus()]
		status = &st
	default:
		return nil, newError(connect.CodeInvalidArgument, "status must be active or paused")
	}
	f, err := g.s.UpdateFeed(req.GetFeed(), status, req.Schedule)
	if err != nil {
		return nil, g.rpcError(err)
	}
	return &pb.UpdateFeedResponse{Feed: feedProto(f)}, nil
}

func (g *rpcAPI) DeleteFeed(_ context.Context, req *pb.DeleteFeedRequest) (*pb.DeleteFeedResponse, error) {
	if err := g.s.store.DeleteFeed(req.GetFeed()); err != nil {
		return nil, g.rpcError(err)
	}
	return &pb.DeleteFeedResponse{}, nil
}

func (g *rpcAPI) CheckFeeds(ctx context.Context, _ *pb.CheckFeedsRequest) (*pb.CheckFeedsResponse, error) {
	out, err := g.s.CheckFeeds(ctx)
	if err != nil {
		return nil, g.rpcError(err)
	}
	r := &pb.CheckFeedsResponse{Checked: int32(out.Checked), NewItems: int32(out.New)} //nolint:gosec // small counts
	if out.Run != nil {
		r.Saved = int32(out.Run.Saved) //nolint:gosec // small counts
	}
	return r, nil
}
