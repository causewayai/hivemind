// Package link holds what build.sh links into the daemon. This file only keeps
// the daemon's own dependencies in this module's go.mod: the packages build.sh
// assembles are virtual, so `go mod tidy` cannot see them.
package link

import (
	_ "github.com/causewayai/hivemind/internal/config"    // the daemon's
	_ "github.com/causewayai/hivemind/internal/mcpserver" // the daemon's
)
