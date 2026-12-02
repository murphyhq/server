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
	if cover := notification.GetCover(); cover != nil {
		return coverWords(notification, cover)
	}
	if reminder := notification.GetShiftReminder(); reminder != nil {
		return shiftWords(notification.GetReason(), reminder, notification.GetTimeZone())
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
		words = manualWords(words, notification.GetManual(), headline)
		words.Lines = append(words.Lines, "", "Acknowledge it in the Murphy app to stop the escalation.")
	case murphy.NotificationReason_NOTIFICATION_REASON_ACKNOWLEDGED:
		words.Title = "Acknowledged: " + headline
	case murphy.NotificationReason_NOTIFICATION_REASON_RESOLVED:
		words.Title = "Resolved: " + headline
	}
	return words
}

func manualWords(words Words, manual *murphy.ManualPage, headline string) Words {
	if manual == nil {
		return words
	}
	asker := murphy.Or(manual.GetActorName(), "Someone")
	words.Title = asker + " paged you: " + headline
	words.Lines = append(words.Lines, "", asker+" paged you by hand.")
	if message := strings.TrimSpace(manual.GetMessage()); message != "" {
		words.Lines = append(words.Lines, "", message)
	}
	return words
}

func shiftWords(reason murphy.NotificationReason, reminder *murphy.ShiftReminder, timeZone string) Words {
	zone, err := time.LoadLocation(timeZone)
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
	return at.Format("15:04") + ", " + place(zone)
}

func place(zone *time.Location) string {
	name := zone.String()
	if _, city, found := strings.Cut(name, "/"); found {
		name = strings.ReplaceAll(city[strings.LastIndex(city, "/")+1:], "_", " ")
	}
	return name + " time"
}

func coverWords(notification *murphy.Notification, cover *murphy.CoverNotice) Words {
	zone, err := time.LoadLocation(notification.GetTimeZone())
	if err != nil {
		zone = time.UTC
	}
	schedule := strings.Join(strings.Fields(cover.GetScheduleName()), " ")
	who := strings.Join(strings.Fields(cover.GetCoveringName()), " ")
	when := period(cover.GetShift().GetStartsAt().AsTime(), cover.GetShift().GetEndsAt().AsTime(), zone)
	covering := notification.GetUserId() == cover.GetOverride().GetUserId()
	switch {
	case notification.GetReason() == murphy.NotificationReason_NOTIFICATION_REASON_OVERRIDE_DELETED && covering:
		return Words{Title: "You're no longer covering " + schedule, Lines: []string{"You're no longer on call for " + schedule + " " + when + "."}}
	case notification.GetReason() == murphy.NotificationReason_NOTIFICATION_REASON_OVERRIDE_DELETED:
		return Words{Title: who + " is no longer covering your shift on " + schedule, Lines: []string{"You're on call for " + schedule + " again " + when + "."}}
	case covering:
		return Words{Title: "You're covering " + schedule, Lines: []string{"You're on call for " + schedule + " " + when + "."}}
	default:
		return Words{Title: who + " is covering your shift on " + schedule, Lines: []string{who + " is on call for " + schedule + " instead of you " + when + "."}}
	}
}

func period(from, to time.Time, zone *time.Location) string {
	from, to = from.In(zone), to.In(zone)
	end := to.Format("15:04")
	if from.YearDay() != to.YearDay() || from.Year() != to.Year() {
		end = to.Format("Monday 2 January") + " at " + end
	}
	return "from " + from.Format("Monday 2 January") + " at " + from.Format("15:04") + " to " + end + ", " + place(zone)
}
