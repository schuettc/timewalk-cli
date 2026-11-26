// Package buildinfo holds the values baked into each build by -ldflags:
//
//	-X github.com/schuettc/timewalk-cli/internal/buildinfo.Version=0.1.0
//	-X github.com/schuettc/timewalk-cli/internal/buildinfo.Channel=stable
//	-X github.com/schuettc/timewalk-cli/internal/buildinfo.Issuer=https://clerk.timewalk.gg
//	-X github.com/schuettc/timewalk-cli/internal/buildinfo.ClientID=<client id>
//	-X github.com/schuettc/timewalk-cli/internal/buildinfo.APIURL=https://mcp.timewalk.gg/mcp
//
// The issuer, client id and API URL differ per channel (stable builds sign in
// to Clerk's production instance, dev builds to its development instance).
// The defaults below are placeholders until the Clerk application exists.
package buildinfo

// Version is the CLI's own version.
var Version = "dev"

// Channel is the release channel this build came from: stable or dev.
var Channel = "dev"

// Issuer is the Clerk instance the CLI signs in to (its Frontend API URL).
var Issuer = "https://clerk.timewalk.invalid"

// ClientID is the public OAuth client id of the timewalk CLI on that instance.
var ClientID = "placeholder-client-id"

// APIURL is the timewalk API's MCP endpoint.
var APIURL = "https://mcp.timewalk.gg/mcp"
