package notifications

import (
	"fmt"
	"strings"
	"time"

	"github.com/murphyhq/server"
)

type Words struct {
	Title string
	Lines []string
}

func WordsFor(notification *murphy.Notification) Words {
	if subject, _ := SubjectOf(notification); subject == "test" {
		return Words{Title: "Test page", Lines: []string{
			"This is a test page from Murphy.",
			"",
			"If you're reading this, Murphy can reach you here when you're paged.",
		}}
	}
	if reminder := notification.GetShiftReminder(); reminder != nil {
		return shiftWords(notification.GetReason(), reminder)
	}
	incident := notification.GetIncident()
	headline := fmt.Sprintf("#%d %s", incident.GetNumber(), strings.Join(strings.Fields(incident.GetTitle()), " "))
	words := Words{Title: headline, Lines: []string{
		headline,
		"",
		"Status: " + incident.GetStatus().Text(),
		"Urgency: " + incident.GetUrgency().Text(),
	}}
	switch notification.GetReason() {
	case murphy.NotificationReason_NOTIFICATION_REASON_PAGED:
		words.Lines = append(words.Lines, "", "Acknowledge it in the Murphy app to stop the escalation.")
	case murphy.NotificationReason_NOTIFICATION_REASON_ACKNOWLEDGED:
		words.Title = "Acknowledged: " + headline
	case murphy.NotificationReason_NOTIFICATION_REASON_RESOLVED:
		words.Title = "Resolved: " + headline
	}
	return words
}

func shiftWords(reason murphy.NotificationReason, reminder *murphy.ShiftReminder) Words {
	zone, err := time.LoadLocation(reminder.GetTimeZone())
	if err != nil {
		zone = time.UTC
	}
	schedule := strings.Join(strings.Fields(reminder.GetShift().GetScheduleName()), " ")
	if reason == murphy.NotificationReason_NOTIFICATION_REASON_SHIFT_ENDED {
		ended := reminder.GetShift().GetEndsAt().AsTime().In(zone)
		return Words{Title: "Your on-call shift on " + schedule + " has ended", Lines: []string{
			"Your on-call shift on " + schedule + " ended at " + clock(ended, zone) + ".",
		}}
	}
	starts := reminder.GetShift().GetStartsAt().AsTime().In(zone)
	return Words{Title: "Your on-call shift on " + schedule + " starts at " + starts.Format("15:04"), Lines: []string{
		"Your on-call shift on " + schedule + " starts " + starts.Format("Monday 2 January") + " at " + clock(starts, zone) + ".",
		"",
		"Pages for " + schedule + " will reach you from then.",
	}}
}

func clock(at time.Time, zone *time.Location) string {
	place := zone.String()
	if _, city, found := strings.Cut(place, "/"); found {
		place = strings.ReplaceAll(city[strings.LastIndex(city, "/")+1:], "_", " ")
	}
	return at.Format("15:04") + ", " + place + " time"
}
