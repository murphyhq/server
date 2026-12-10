package router

import (
	"context"
	"time"

	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/murphyhq/server"
	"github.com/murphyhq/server/internal/tracer"
)

func (s *Server) ListSchedules(ctx context.Context, request ListSchedulesRequestObject) (_ ListSchedulesResponseObject, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	n := newNames()
	schedules, next, err := s.oncall.ListSchedules(ctx, text(request.Params.TeamId), text(request.Params.Q), page(request.Params.Limit, request.Params.Cursor))
	if err != nil {
		return nil, err
	}
	items := make([]Schedule, len(schedules))
	for i, schedule := range schedules {
		items[i] = toSchedule(schedule, n)
	}
	return ListSchedules200JSONResponse{Items: items, NextCursor: next}, s.name(ctx, n)
}

func (s *Server) CreateSchedule(ctx context.Context, request CreateScheduleRequestObject) (_ CreateScheduleResponseObject, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	schedule, err := s.oncall.CreateSchedule(ctx, fromScheduleInput(request.Body))
	if err != nil {
		return nil, err
	}
	return CreateSchedule201JSONResponse(toSchedule(schedule, nil)), nil
}

func (s *Server) GetSchedule(ctx context.Context, request GetScheduleRequestObject) (_ GetScheduleResponseObject, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	n := newNames()
	schedule, err := s.oncall.GetSchedule(ctx, request.Id)
	if err != nil {
		return nil, err
	}
	return GetSchedule200JSONResponse(toSchedule(schedule, n)), s.name(ctx, n)
}

func (s *Server) UpdateSchedule(ctx context.Context, request UpdateScheduleRequestObject) (_ UpdateScheduleResponseObject, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	in := fromScheduleInput(request.Body)
	in.Id = request.Id
	schedule, err := s.oncall.UpdateSchedule(ctx, in)
	if err != nil {
		return nil, err
	}
	return UpdateSchedule200JSONResponse(toSchedule(schedule, nil)), nil
}

func (s *Server) DeleteSchedule(ctx context.Context, request DeleteScheduleRequestObject) (_ DeleteScheduleResponseObject, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	if err := s.oncall.DeleteSchedule(ctx, request.Id); err != nil {
		return nil, err
	}
	return DeleteSchedule204Response{}, nil
}

func (s *Server) ListOverrides(ctx context.Context, request ListOverridesRequestObject) (_ ListOverridesResponseObject, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	n := newNames()
	endsAfter := time.Now()
	if request.Params.EndsAfter != nil {
		endsAfter = *request.Params.EndsAfter
	}
	scheduleName, overrides, err := s.oncall.ListOverrides(ctx, request.Id, endsAfter)
	if err != nil {
		return nil, err
	}
	n.knowSchedule(request.Id, scheduleName)
	items := make([]Override, len(overrides))
	for i, override := range overrides {
		items[i] = toOverride(override, n)
	}
	return ListOverrides200JSONResponse{Items: items}, s.name(ctx, n)
}

func (s *Server) CreateOverride(ctx context.Context, request CreateOverrideRequestObject) (_ CreateOverrideResponseObject, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	override, err := s.oncall.CreateOverride(ctx, &murphy.Override{
		ScheduleId: request.Id,
		UserId:     request.Body.User.Id,
		StartsAt:   timestamppb.New(request.Body.StartsAt),
		EndsAt:     timestamppb.New(request.Body.EndsAt),
	})
	if err != nil {
		return nil, err
	}
	return CreateOverride201JSONResponse(toOverride(override, nil)), nil
}

func (s *Server) DeleteOverride(ctx context.Context, request DeleteOverrideRequestObject) (_ DeleteOverrideResponseObject, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	if err := s.oncall.DeleteOverride(ctx, request.Id); err != nil {
		return nil, err
	}
	return DeleteOverride204Response{}, nil
}

func (s *Server) GetOnCall(ctx context.Context, request GetOnCallRequestObject) (_ GetOnCallResponseObject, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	at := time.Now().UTC()
	if request.Params.At != nil {
		at = *request.Params.At
	}
	user, err := s.oncall.OnCall(ctx, request.Id, at)
	if err != nil {
		return nil, err
	}
	n := newNames()
	out := GetOnCall200JSONResponse{At: at}
	if user != "" {
		reference := n.user(user)
		out.User = &reference
	}
	return out, s.name(ctx, n)
}

func fromScheduleInput(in *ScheduleInput) *murphy.Schedule {
	schedule := &murphy.Schedule{Name: in.Name, TimeZone: text(in.TimeZone)}
	if in.Teams != nil {
		schedule.TeamIds = ids(*in.Teams)
	}
	for _, layer := range in.Layers {
		schedule.Layers = append(schedule.Layers, &murphy.Layer{
			Name:         text(layer.Name),
			Participants: ids(layer.Participants),
			TurnLength:   durationpb.New(time.Duration(layer.TurnLengthSeconds) * time.Second),
			StartsAt:     timestamppb.New(layer.StartsAt),
		})
	}
	return schedule
}

func toSchedule(schedule *murphy.Schedule, n *names) Schedule {
	out := Schedule{
		Id:        schedule.GetId(),
		Name:      schedule.GetName(),
		TimeZone:  schedule.GetTimeZone(),
		Teams:     each(schedule.GetTeamIds(), n.team),
		Layers:    []Layer{},
		CreatedAt: schedule.GetCreatedAt().AsTime(),
		UpdatedAt: schedule.GetUpdatedAt().AsTime(),
	}
	for _, layer := range schedule.GetLayers() {
		l := Layer{
			Participants:      each(layer.GetParticipants(), n.user),
			TurnLengthSeconds: int64(layer.GetTurnLength().AsDuration() / time.Second),
			StartsAt:          layer.GetStartsAt().AsTime(),
		}
		if name := layer.GetName(); name != "" {
			l.Name = &name
		}
		out.Layers = append(out.Layers, l)
	}
	return out
}

func toOverride(override *murphy.Override, n *names) Override {
	return Override{
		Id:        override.GetId(),
		Schedule:  n.schedule(override.GetScheduleId()),
		User:      n.user(override.GetUserId()),
		StartsAt:  override.GetStartsAt().AsTime(),
		EndsAt:    override.GetEndsAt().AsTime(),
		CreatedAt: override.GetCreatedAt().AsTime(),
	}
}

func (s *Server) ListOnCall(ctx context.Context, request ListOnCallRequestObject) (_ ListOnCallResponseObject, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	at := time.Now().UTC()
	if request.Params.At != nil {
		at = *request.Params.At
	}
	found, next, err := s.oncall.ListOnCall(ctx, all(request.Params.UserId), at, page(request.Params.Limit, request.Params.Cursor))
	if err != nil {
		return nil, err
	}
	n := newNames()
	items := make([]ScheduleOnCall, len(found))
	for i, onCall := range found {
		n.knowSchedule(onCall.Schedule.GetId(), onCall.Schedule.GetName())
		items[i] = ScheduleOnCall{Schedule: n.schedule(onCall.Schedule.GetId()), At: at}
		if onCall.UserID != "" {
			user := n.user(onCall.UserID)
			items[i].User = &user
		}
	}
	return ListOnCall200JSONResponse{Items: items, NextCursor: next}, s.name(ctx, n)
}

func (s *Server) ListShifts(ctx context.Context, request ListShiftsRequestObject) (_ ListShiftsResponseObject, err error) {
	ctx, span := tracer.Span(ctx)
	defer span.End(&err)

	from := time.Now().UTC()
	if request.Params.From != nil {
		from = *request.Params.From
	}
	to := from.Add(7 * 24 * time.Hour)
	if request.Params.To != nil {
		to = *request.Params.To
	}
	found, next, err := s.oncall.ListShifts(ctx, all(request.Params.UserId), from, to, page(request.Params.Limit, request.Params.Cursor))
	if err != nil {
		return nil, err
	}
	n := newNames()
	items := make([]Shift, len(found))
	for i, shift := range found {
		items[i] = Shift{Schedule: n.schedule(shift.GetScheduleId()), User: n.user(shift.GetUserId()), StartsAt: shift.GetStartsAt().AsTime(), EndsAt: shift.GetEndsAt().AsTime()}
	}
	return ListShifts200JSONResponse{Items: items, NextCursor: next}, s.name(ctx, n)
}
