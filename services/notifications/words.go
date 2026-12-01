package notifications

import (
	"fmt"
	"strings"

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
