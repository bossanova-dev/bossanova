package daemonrpc

import (
	"context"

	"connectrpc.com/connect"

	"github.com/recurser/boss/internal/adapter/rpcerror"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// --- Human tasks: what agent chats need a person for ---

func (c *LocalClient) CreateHumanTask(ctx context.Context, req *pb.CreateHumanTaskRequest) (*pb.HumanTask, error) {
	resp, err := c.rpc.CreateHumanTask(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg.GetHumanTask(), nil
}

func (c *LocalClient) GetHumanTask(ctx context.Context, id string) (*pb.HumanTask, error) {
	resp, err := c.rpc.GetHumanTask(ctx, connect.NewRequest(&pb.GetHumanTaskRequest{Id: id}))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg.GetHumanTask(), nil
}

func (c *LocalClient) ListHumanTasks(ctx context.Context, req *pb.ListHumanTasksRequest) ([]*pb.HumanTask, error) {
	resp, err := c.rpc.ListHumanTasks(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg.GetHumanTasks(), nil
}

func (c *LocalClient) AnswerHumanTask(ctx context.Context, req *pb.AnswerHumanTaskRequest) (*pb.HumanTask, error) {
	resp, err := c.rpc.AnswerHumanTask(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg.GetHumanTask(), nil
}

func (c *LocalClient) CancelHumanTask(ctx context.Context, id string) (*pb.HumanTask, error) {
	resp, err := c.rpc.CancelHumanTask(ctx, connect.NewRequest(&pb.CancelHumanTaskRequest{Id: id}))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg.GetHumanTask(), nil
}

func (c *LocalClient) AssignHumanTask(ctx context.Context, id, assignee string) (*pb.HumanTask, error) {
	resp, err := c.rpc.AssignHumanTask(ctx, connect.NewRequest(&pb.AssignHumanTaskRequest{Id: id, Assignee: assignee}))
	if err != nil {
		return nil, rpcerror.WrapError(err)
	}
	return resp.Msg.GetHumanTask(), nil
}
