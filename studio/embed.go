package studio

import "embed"

// StaticFS embeds the existing resomatcha-studio Web UI assets verbatim.
//
//go:embed static/*
var StaticFS embed.FS
