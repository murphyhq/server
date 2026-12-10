package murphy

import (
	"errors"
	"strings"
	"unicode/utf8"

	"google.golang.org/protobuf/types/known/timestamppb"
)

const maxNoteLength = 5000

func (i *Incident) Validate() error {
	errs := []error{requireID("service_id", i.GetServiceId()), requireName("title", i.GetTitle())}
	if !i.GetUrgency().valid() {
		errs = append(errs, invalid("urgency", "must be high or low"))
	}
	return errors.Join(errs...)
}

func (r *IncidentRole) Validate() error {
	return requireName("name", r.GetName())
}

func (i *Incident) Open() bool {
	return i.GetStatus() != IncidentStatus_INCIDENT_STATUS_RESOLVED
}

func (i *Incident) Resolve(at *timestamppb.Timestamp) bool {
	if !i.Open() {
		return false
	}
	i.Status = IncidentStatus_INCIDENT_STATUS_RESOLVED
	i.ResolvedAt = at
	i.UpdatedAt = at
	return true
}

func ValidateNote(text string) error {
	switch {
	case strings.TrimSpace(text) == "":
		return invalid("text", "is required")
	case utf8.RuneCountInString(text) > maxNoteLength:
		return invalid("text", "must be at most 5000 characters")
	}
	return nil
}

func (s IncidentStatus) Text() string {
	return enumText(s, "INCIDENT_STATUS_")
}

func IncidentStatusFromText(text string) IncidentStatus {
	return enumFromText[IncidentStatus](IncidentStatus_value, "INCIDENT_STATUS_", text)
}

func (t TimelineEntryType) Text() string {
	return enumText(t, "TIMELINE_ENTRY_TYPE_")
}

func TimelineEntryTypeFromText(text string) TimelineEntryType {
	return enumFromText[TimelineEntryType](TimelineEntryType_value, "TIMELINE_ENTRY_TYPE_", text)
}
