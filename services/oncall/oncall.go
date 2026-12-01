package oncall

import (
	"slices"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/murphyhq/server"
)

const day = 24 * time.Hour

func onCall(schedule *murphy.Schedule, at time.Time, overrides []*murphy.Override) string {
	var winner *murphy.Override
	for _, override := range overrides {
		if covers(override, at) && (winner == nil || override.GetStartsAt().AsTime().After(winner.GetStartsAt().AsTime())) {
			winner = override
		}
	}
	if winner != nil {
		return winner.GetUserId()
	}

	zone, err := time.LoadLocation(schedule.GetTimeZone())
	if err != nil {
		zone = time.UTC
	}
	layers := schedule.GetLayers()
	for i := len(layers) - 1; i >= 0; i-- {
		if user := layerOnCall(layers[i], at, zone); user != "" {
			return user
		}
	}
	return ""
}

func covers(override *murphy.Override, at time.Time) bool {
	return !at.Before(override.GetStartsAt().AsTime()) && at.Before(override.GetEndsAt().AsTime())
}

func layerOnCall(layer *murphy.Layer, at time.Time, zone *time.Location) string {
	participants := layer.GetParticipants()
	turn := layer.GetTurnLength().AsDuration()
	start := layer.GetStartsAt().AsTime()
	if len(participants) == 0 || turn <= 0 || at.Before(start) {
		return ""
	}
	return participants[turns(start.In(zone), at.In(zone), turn)%int64(len(participants))]
}

func turns(start, at time.Time, turn time.Duration) int64 {
	if turn%day != 0 {
		return int64(at.Sub(start) / turn)
	}
	days := int(at.Sub(start) / day)
	for start.AddDate(0, 0, days).After(at) {
		days--
	}
	for !start.AddDate(0, 0, days+1).After(at) {
		days++
	}
	return int64(days) / int64(turn/day)
}

func shifts(schedule *murphy.Schedule, overrides []*murphy.Override, from, to time.Time) []*murphy.Shift {
	var found []*murphy.Shift
	start, user := from, onCall(schedule, from, overrides)
	for _, change := range append(changes(schedule, overrides, from, to), to) {
		next := ""
		if change.Before(to) {
			next = onCall(schedule, change, overrides)
		}
		if next == user && change.Before(to) {
			continue
		}
		if user != "" {
			found = append(found, &murphy.Shift{ScheduleId: schedule.GetId(), ScheduleName: schedule.GetName(), UserId: user, StartsAt: timestamppb.New(start), EndsAt: timestamppb.New(change)})
		}
		start, user = change, next
	}
	return found
}

func changes(schedule *murphy.Schedule, overrides []*murphy.Override, from, to time.Time) []time.Time {
	var points []time.Time
	add := func(at time.Time) {
		if at.After(from) && at.Before(to) {
			points = append(points, at)
		}
	}
	for _, override := range overrides {
		add(override.GetStartsAt().AsTime())
		add(override.GetEndsAt().AsTime())
	}
	zone, err := time.LoadLocation(schedule.GetTimeZone())
	if err != nil {
		zone = time.UTC
	}
	for _, layer := range schedule.GetLayers() {
		turn, start := layer.GetTurnLength().AsDuration(), layer.GetStartsAt().AsTime().In(zone)
		if turn <= 0 {
			continue
		}
		first := int64(0)
		if from.After(start) {
			first = turns(start, from.In(zone), turn)
		}
		for k := first; ; k++ {
			at := handoff(start, turn, k)
			if !at.Before(to) {
				break
			}
			add(at)
		}
	}
	slices.SortFunc(points, func(a, b time.Time) int { return a.Compare(b) })
	return slices.CompactFunc(points, func(a, b time.Time) bool { return a.Equal(b) })
}

func handoff(start time.Time, turn time.Duration, k int64) time.Time {
	if turn%day == 0 {
		return start.AddDate(0, 0, int(k)*int(turn/day))
	}
	return start.Add(time.Duration(k) * turn)
}
