package socketbackend

import (
	"context"

	"connectrpc.com/connect"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

func (b *Backend) CreateHumanTask(ctx context.Context, req *pb.CreateHumanTaskRequest) (*pb.HumanTask, error) {
	resp, err := b.rpc.CreateHumanTask(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, err
	}
	return resp.Msg.GetHumanTask(), nil
}

func (b *Backend) GetHumanTask(ctx context.Context, id string) (*pb.HumanTask, error) {
	resp, err := b.rpc.GetHumanTask(ctx, connect.NewRequest(&pb.GetHumanTaskRequest{Id: id}))
	if err != nil {
		return nil, err
	}
	return resp.Msg.GetHumanTask(), nil
}

func (b *Backend) ListHumanTasks(ctx context.Context, req *pb.ListHumanTasksRequest) ([]*pb.HumanTask, error) {
	resp, err := b.rpc.ListHumanTasks(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, err
	}
	return resp.Msg.GetHumanTasks(), nil
}

func (b *Backend) AnswerHumanTask(ctx context.Context, req *pb.AnswerHumanTaskRequest) (*pb.HumanTask, error) {
	resp, err := b.rpc.AnswerHumanTask(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, err
	}
	return resp.Msg.GetHumanTask(), nil
}

func (b *Backend) CancelHumanTask(ctx context.Context, id string) (*pb.HumanTask, error) {
	resp, err := b.rpc.CancelHumanTask(ctx, connect.NewRequest(&pb.CancelHumanTaskRequest{Id: id}))
	if err != nil {
		return nil, err
	}
	return resp.Msg.GetHumanTask(), nil
}

func (b *Backend) AssignHumanTask(ctx context.Context, id, assignee string) (*pb.HumanTask, error) {
	resp, err := b.rpc.AssignHumanTask(ctx, connect.NewRequest(&pb.AssignHumanTaskRequest{Id: id, Assignee: assignee}))
	if err != nil {
		return nil, err
	}
	return resp.Msg.GetHumanTask(), nil
}
