package murphy

import (
	"time"
)

func (s ServiceStatus) Text() string {
	return enumText(s, "SERVICE_STATUS_")
}

func ServiceStatusFromText(text string) ServiceStatus {
	return enumFromText[ServiceStatus](ServiceStatus_value, "SERVICE_STATUS_", text)
}

func (t IntegrationType) Text() string {
	return enumText(t, "INTEGRATION_TYPE_")
}

func IntegrationTypeFromText(text string) IntegrationType {
	return enumFromText[IntegrationType](IntegrationType_value, "INTEGRATION_TYPE_", text)
}

func (s IntegrationStatus) Text() string {
	return enumText(s, "INTEGRATION_STATUS_")
}

func IntegrationStatusFromText(text string) IntegrationStatus {
	return enumFromText[IntegrationStatus](IntegrationStatus_value, "INTEGRATION_STATUS_", text)
}

func (i *Integration) Accepts(keyVersion int32, at time.Time) bool {
	if i.GetStatus() != IntegrationStatus_INTEGRATION_STATUS_ACTIVE {
		return false
	}
	if keyVersion == i.GetKeyVersion() {
		return true
	}
	until := i.GetPreviousKeyValidUntil()
	return keyVersion == i.GetKeyVersion()-1 && until != nil && at.Before(until.AsTime())
}
