package murphy

import (
	"errors"
	"fmt"
	"net/mail"
	"unicode/utf8"
)

const (
	maxManualTargets = 10
	maxPageMessage   = 1000
)

func (p *ManualPage) Validate() error {
	var errs []error
	if len(p.GetTargets()) == 0 || len(p.GetTargets()) > maxManualTargets {
		errs = append(errs, invalid("targets", "must have between 1 and 10 targets"))
	}
	for i, target := range p.GetTargets() {
		field := fmt.Sprintf("targets[%d]", i)
		if !target.GetType().valid() {
			errs = append(errs, invalid(field+".type", "must be user or schedule"))
		}
		errs = append(errs, requireID(field+".id", target.GetId()))
	}
	if utf8.RuneCountInString(p.GetMessage()) > maxPageMessage {
		errs = append(errs, invalid("message", "must be at most 1000 characters"))
	}
	return errors.Join(errs...)
}

func (p *EmailProvider) Validate() error {
	var errs []error
	if p.GetType() != EmailProviderType_EMAIL_PROVIDER_TYPE_SMTP {
		errs = append(errs, invalid("type", "must be smtp"))
	}
	if _, err := mail.ParseAddress(p.GetFrom()); err != nil {
		errs = append(errs, invalid("from", "must be an email address, as in Murphy <murphy@example.com>"))
	}
	if p.GetHost() == "" {
		errs = append(errs, invalid("host", "is required"))
	}
	if p.GetPort() < 1 || p.GetPort() > 65535 {
		errs = append(errs, invalid("port", "must be between 1 and 65535"))
	}
	if p.GetSecret() != "" {
		errs = append(errs, validSecretReference("secret", p.GetSecret()))
	}
	if p.GetSecret() != "" && p.GetUsername() == "" {
		errs = append(errs, invalid("username", "is required with a secret"))
	}
	return errors.Join(errs...)
}

func (t EmailProviderType) Text() string {
	return enumText(t, "EMAIL_PROVIDER_TYPE_")
}

func EmailProviderTypeFromText(text string) EmailProviderType {
	return enumFromText[EmailProviderType](EmailProviderType_value, "EMAIL_PROVIDER_TYPE_", text)
}

func (s EmailProviderStatus) Text() string {
	return enumText(s, "EMAIL_PROVIDER_STATUS_")
}

func EmailProviderStatusFromText(text string) EmailProviderStatus {
	return enumFromText[EmailProviderStatus](EmailProviderStatus_value, "EMAIL_PROVIDER_STATUS_", text)
}
