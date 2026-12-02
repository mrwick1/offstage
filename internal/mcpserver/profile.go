package mcpserver

import "github.com/modelcontextprotocol/go-sdk/mcp"

// coreHidden lists the tools the core profile does not register. They are
// low-level; act, steps and browser_act cover their use.
var coreHidden = []string{
	"click", "double_click", "move", "type", "key", "scroll", "drag", "batch", "mirror",
	"browser_eval", "browser_route", "browser_emulate", "browser_storage",
	"browser_downloads", "browser_notifications", "browser_links",
}

// applyProfile removes the tools that the configured profile hides. Names
// that are not registered are ignored.
func (s *Server) applyProfile(srv *mcp.Server) {
	if s.cfg.Tools == "core" {
		srv.RemoveTools(coreHidden...)
	}
}
