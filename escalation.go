package murphy

func (t EscalationTargetType) Text() string {
	return enumText(t, "ESCALATION_TARGET_TYPE_")
}

func EscalationTargetTypeFromText(text string) EscalationTargetType {
	return enumFromText[EscalationTargetType](EscalationTargetType_value, "ESCALATION_TARGET_TYPE_", text)
}
