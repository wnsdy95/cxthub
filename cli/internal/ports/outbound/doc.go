// Package outbound declares what package app needs from outside it: reading
// the agent tools' records and Git, keeping files under .cxt and calling the
// server. The adapters implement these interfaces.
//
// It imports only package domain.
package outbound
