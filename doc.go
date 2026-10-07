// Package httpdispatcher is the HTTP dispatcher engine and the root of the
// module github.com/Danceiny/httpdispatcher. It registers the methods of service
// values as routes by reflection, authenticates the caller, checks the route's
// permission, decodes the parameters, caches and filters the response and writes
// the envelope. Its subpackages are apimeta, what a method's comment says about
// its route, and tokenstore, the session token stores.
//
// The module never imports hotel. What it needs from its host (logging, metrics,
// a Redis client, and every decision that depends on the host's own tenant,
// customer or permission model) it asks for through plain function values and
// small interfaces that the host installs at start-up (SetLogger, SetMetrics,
// SetHost and SetHooks), so hotel-be, the application that hosts it today, is
// not a requirement for using it.
package httpdispatcher
