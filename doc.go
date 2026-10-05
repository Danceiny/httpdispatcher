// Package httpdispatcher is the root of the dispatcher engine's module,
// github.com/Danceiny/httpdispatcher. It holds no engine code yet: the engine
// moves in package by package, starting with the leaf tokenstore.
//
// The module never imports hotel. What it needs from its host (logging, a Redis
// client, metrics) it asks for through plain function values and small
// interfaces that the host installs at start-up, so the monorepo that hosts it
// today is not a requirement for using it.
package httpdispatcher
