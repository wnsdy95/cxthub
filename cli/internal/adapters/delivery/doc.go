// Package delivery holds the two entry points of cxt: the commands (package
// cli) and the handler of the agent tools' hooks (package hook).
//
// The CXTHub server is a separate program, in the backend module of the
// monorepo; cxt talks to it only over HTTP.
package delivery
