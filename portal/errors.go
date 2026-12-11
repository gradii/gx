//go:build !race && !sigdebug

package portal

// Production error guards (ngDevMode = false):
// Zero defensive assertions and zero error-string allocations on hot attach/detach paths,
// matching Angular CDK's `if (typeof ngDevMode === 'undefined' || ngDevMode)` gates.

func checkNotNilPortal(_ Any)                   {}
func checkNotNilOutlet(_ Outlet)                {}
func checkPortalNotAlreadyAttached(_ Outlet)    {}
func checkOutletNotDisposed(_ bool)             {}
func checkPortalIsAttached(_ bool)              {}
func checkKnownPortalType()                     {}
func checkNodePortalHasParent(_ error)          {}
