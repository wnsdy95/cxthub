// Package windowsintegration holds tests of how cxt uses the file system
// and processes of a real system, which the cli-windows-integration job of
// .github/workflows/ci.yml runs on a Windows runner: go test -tags
// windowsintegration -run '^TestWindowsIntegration'. Their files carry the
// windowsintegration build tag, so the ordinary test run leaves them out.
// They also pass on Unix, where they can be run the same way.
package windowsintegration
