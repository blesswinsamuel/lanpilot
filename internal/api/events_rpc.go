package api

import (
	"context"
	"errors"

	"connectrpc.com/connect"
	lanpilotv1 "github.com/blesswinsamuel/lanpilot/gen/go/lanpilot/v1"
	"github.com/blesswinsamuel/lanpilot/internal/events"
)

func eventToProto(ev events.Event) *lanpilotv1.SystemEvent {
	return &lanpilotv1.SystemEvent{
		Id:            ev.ID,
		TimestampUnix: ev.Timestamp.Unix(),
		Kind:          string(ev.Kind),
		Severity:      string(ev.Severity),
		Title:         ev.Title,
		Message:       ev.Message,
		Target:        ev.Target,
	}
}

func (s *LanpilotService) ListEvents(
	ctx context.Context,
	req *connect.Request[lanpilotv1.ListEventsRequest],
) (*connect.Response[lanpilotv1.ListEventsResponse], error) {
	if s.d.Store == nil {
		return connect.NewResponse(&lanpilotv1.ListEventsResponse{}), nil
	}
	evList, err := s.d.Store.ListEvents(int(req.Msg.Limit), req.Msg.Kind)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	out := make([]*lanpilotv1.SystemEvent, len(evList))
	for i, ev := range evList {
		out[i] = eventToProto(ev)
	}
	return connect.NewResponse(&lanpilotv1.ListEventsResponse{Events: out}), nil
}

func (s *LanpilotService) StreamEvents(
	ctx context.Context,
	req *connect.Request[lanpilotv1.StreamEventsRequest],
	stream *connect.ServerStream[lanpilotv1.StreamEventsResponse],
) error {
	if s.d.Bus == nil {
		return connect.NewError(connect.CodeUnavailable, errors.New("event bus not configured"))
	}
	ch, unsub := s.d.Bus.Subscribe(32)
	defer unsub()
	for {
		select {
		case <-ctx.Done():
			return nil
		case ev, ok := <-ch:
			if !ok {
				return nil
			}
			if err := stream.Send(&lanpilotv1.StreamEventsResponse{Event: eventToProto(ev)}); err != nil {
				return err
			}
		}
	}
}
