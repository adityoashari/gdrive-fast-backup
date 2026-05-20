package core

// BundledClientID and BundledClientSecret are injected at build time via -ldflags.
// They always contain "PLACEHOLDER" in source — never hardcode real values here.
var (
	BundledClientID     = "PLACEHOLDER"
	BundledClientSecret = "PLACEHOLDER"
)
