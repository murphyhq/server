package murphy

import ()

func (s *Schedule) Validate() error {
	return validTimeZone(s.GetTimeZone())
}

func (o *Override) Validate() error {
	if !o.GetEndsAt().AsTime().After(o.GetStartsAt().AsTime()) {
		return invalid("ends_at", "must be after starts_at")
	}
	return nil
}
