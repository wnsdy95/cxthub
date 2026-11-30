// Package app implements what each cxt command does, independent of how files
// are read or the server is reached.
//
// Its services take the interfaces of package outbound, which the adapters
// implement, and the cxt command builds them with the real adapters. Where
// each tool needs its own adapter, such as a codec or a session writer, a
// service takes a map keyed by the tool.
package app
