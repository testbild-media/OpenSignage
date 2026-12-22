package app

import (
	"opensignage/internal/server/core"
	"opensignage/internal/server/webdisplays"
)

func init() { Register(func(a *core.App) any { return webdisplays.New(a) }) }
