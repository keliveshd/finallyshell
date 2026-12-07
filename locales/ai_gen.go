package locales

import "github.com/egoist/mygo/i18n"

// The messages of the AI features (the AI page of the options and the AI
// tab of the bottom panel). They live here rather than in catalog_gen.go,
// which mygo generate writes and would overwrite.
//
// This copies the shape catalog_gen.go gives every message: a package
// function that says it in the app's language, and a Messages method that
// says it in msgs'.

// TabAI says "AI" in the language the app shows.
func TabAI() string { return In(i18n.Locale()).TabAI() }

// TabAI says "AI" in the language of msgs.
func (msgs Messages) TabAI() string {
	return Catalog.Format(msgs.locale, "tabAI", nil)
}

// AIHint says the AI tab's hint line in the language the app shows.
func AIHint() string { return In(i18n.Locale()).AIHint() }

// AIHint says the AI tab's hint line in the language of msgs.
func (msgs Messages) AIHint() string {
	return Catalog.Format(msgs.locale, "aiHint", nil)
}

// AINewChat says "New chat" in the language the app shows.
func AINewChat() string { return In(i18n.Locale()).AINewChat() }

// AINewChat says "New chat" in the language of msgs.
func (msgs Messages) AINewChat() string {
	return Catalog.Format(msgs.locale, "aiNewChat", nil)
}

// AIInputPlaceholder says the assistant's input placeholder in the
// language the app shows.
func AIInputPlaceholder() string { return In(i18n.Locale()).AIInputPlaceholder() }

// AIInputPlaceholder says the assistant's input placeholder in the
// language of msgs.
func (msgs Messages) AIInputPlaceholder() string {
	return Catalog.Format(msgs.locale, "aiInputPlaceholder", nil)
}

// AISend says "Send" in the language the app shows.
func AISend() string { return In(i18n.Locale()).AISend() }

// AISend says "Send" in the language of msgs.
func (msgs Messages) AISend() string {
	return Catalog.Format(msgs.locale, "aiSend", nil)
}

// AIModeObserver says "Answer only" in the language the app shows.
func AIModeObserver() string { return In(i18n.Locale()).AIModeObserver() }

// AIModeObserver says "Answer only" in the language of msgs.
func (msgs Messages) AIModeObserver() string {
	return Catalog.Format(msgs.locale, "aiModeObserver", nil)
}

// AIModeConfirm says "Ask first" in the language the app shows.
func AIModeConfirm() string { return In(i18n.Locale()).AIModeConfirm() }

// AIModeConfirm says "Ask first" in the language of msgs.
func (msgs Messages) AIModeConfirm() string {
	return Catalog.Format(msgs.locale, "aiModeConfirm", nil)
}

// AIModeAuto says "Auto-run" in the language the app shows.
func AIModeAuto() string { return In(i18n.Locale()).AIModeAuto() }

// AIModeAuto says "Auto-run" in the language of msgs.
func (msgs Messages) AIModeAuto() string {
	return Catalog.Format(msgs.locale, "aiModeAuto", nil)
}

// AIYou says "You" in the language the app shows.
func AIYou() string { return In(i18n.Locale()).AIYou() }

// AIYou says "You" in the language of msgs.
func (msgs Messages) AIYou() string {
	return Catalog.Format(msgs.locale, "aiYou", nil)
}

// AIAssistant says "Assistant" in the language the app shows.
func AIAssistant() string { return In(i18n.Locale()).AIAssistant() }

// AIAssistant says "Assistant" in the language of msgs.
func (msgs Messages) AIAssistant() string {
	return Catalog.Format(msgs.locale, "aiAssistant", nil)
}

// AIToolOutput says "Output" in the language the app shows.
func AIToolOutput() string { return In(i18n.Locale()).AIToolOutput() }

// AIToolOutput says "Output" in the language of msgs.
func (msgs Messages) AIToolOutput() string {
	return Catalog.Format(msgs.locale, "aiToolOutput", nil)
}

// AIConfirm says "Run this command?" in the language the app shows.
func AIConfirm() string { return In(i18n.Locale()).AIConfirm() }

// AIConfirm says "Run this command?" in the language of msgs.
func (msgs Messages) AIConfirm() string {
	return Catalog.Format(msgs.locale, "aiConfirm", nil)
}

// AIRun says "Run" in the language the app shows.
func AIRun() string { return In(i18n.Locale()).AIRun() }

// AIRun says "Run" in the language of msgs.
func (msgs Messages) AIRun() string {
	return Catalog.Format(msgs.locale, "aiRun", nil)
}

// AICancel says "Cancel" in the language the app shows.
func AICancel() string { return In(i18n.Locale()).AICancel() }

// AICancel says "Cancel" in the language of msgs.
func (msgs Messages) AICancel() string {
	return Catalog.Format(msgs.locale, "aiCancel", nil)
}

// AIThinking says "Thinking…" in the language the app shows.
func AIThinking() string { return In(i18n.Locale()).AIThinking() }

// AIThinking says "Thinking…" in the language of msgs.
func (msgs Messages) AIThinking() string {
	return Catalog.Format(msgs.locale, "aiThinking", nil)
}

// AIMissingKey says there is no API key yet in the language the app
// shows.
func AIMissingKey() string { return In(i18n.Locale()).AIMissingKey() }

// AIMissingKey says there is no API key yet in the language of msgs.
func (msgs Messages) AIMissingKey() string {
	return Catalog.Format(msgs.locale, "aiMissingKey", nil)
}

// AINoSession says no session is open in the language the app shows.
func AINoSession() string { return In(i18n.Locale()).AINoSession() }

// AINoSession says no session is open in the language of msgs.
func (msgs Messages) AINoSession() string {
	return Catalog.Format(msgs.locale, "aiNoSession", nil)
}

// OptionsAI says "AI" in the language the app shows.
func OptionsAI() string { return In(i18n.Locale()).OptionsAI() }

// OptionsAI says "AI" in the language of msgs.
func (msgs Messages) OptionsAI() string {
	return Catalog.Format(msgs.locale, "optionsAI", nil)
}

// OptionAIProvider says "Provider" in the language the app shows.
func OptionAIProvider() string { return In(i18n.Locale()).OptionAIProvider() }

// OptionAIProvider says "Provider" in the language of msgs.
func (msgs Messages) OptionAIProvider() string {
	return Catalog.Format(msgs.locale, "optionAIProvider", nil)
}

// OptionAIModel says "Model" in the language the app shows.
func OptionAIModel() string { return In(i18n.Locale()).OptionAIModel() }

// OptionAIModel says "Model" in the language of msgs.
func (msgs Messages) OptionAIModel() string {
	return Catalog.Format(msgs.locale, "optionAIModel", nil)
}

// OptionAIBaseURL says "API base URL" in the language the app shows.
func OptionAIBaseURL() string { return In(i18n.Locale()).OptionAIBaseURL() }

// OptionAIBaseURL says "API base URL" in the language of msgs.
func (msgs Messages) OptionAIBaseURL() string {
	return Catalog.Format(msgs.locale, "optionAIBaseURL", nil)
}

// OptionAIPermission says "Permission" in the language the app shows.
func OptionAIPermission() string { return In(i18n.Locale()).OptionAIPermission() }

// OptionAIPermission says "Permission" in the language of msgs.
func (msgs Messages) OptionAIPermission() string {
	return Catalog.Format(msgs.locale, "optionAIPermission", nil)
}

// OptionAIMaxTokens says "Reply token limit" in the language the app
// shows.
func OptionAIMaxTokens() string { return In(i18n.Locale()).OptionAIMaxTokens() }

// OptionAIMaxTokens says "Reply token limit" in the language of msgs.
func (msgs Messages) OptionAIMaxTokens() string {
	return Catalog.Format(msgs.locale, "optionAIMaxTokens", nil)
}

// OptionAIKey says "API key" in the language the app shows.
func OptionAIKey() string { return In(i18n.Locale()).OptionAIKey() }

// OptionAIKey says "API key" in the language of msgs.
func (msgs Messages) OptionAIKey() string {
	return Catalog.Format(msgs.locale, "optionAIKey", nil)
}

// OptionAIKeyNote says where the key is kept in the language the app
// shows.
func OptionAIKeyNote() string { return In(i18n.Locale()).OptionAIKeyNote() }

// OptionAIKeyNote says where the key is kept in the language of msgs.
func (msgs Messages) OptionAIKeyNote() string {
	return Catalog.Format(msgs.locale, "optionAIKeyNote", nil)
}

// OptionAINote says where the assistant answers in the language the app
// shows.
func OptionAINote() string { return In(i18n.Locale()).OptionAINote() }

// OptionAINote says where the assistant answers in the language of msgs.
func (msgs Messages) OptionAINote() string {
	return Catalog.Format(msgs.locale, "optionAINote", nil)
}
