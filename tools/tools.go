// Package tools pins developer and CI tool dependencies through the tool
// directives in go.mod, so they are resolved and checksum-verified via
// go.sum instead of `go install pkg@version`.
package tools
