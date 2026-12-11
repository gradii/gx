//go:build race || sigdebug

package portal

// Debug/race error guards (ngDevMode = true):
// 1:1 port of @angular/cdk/portal/portal-errors.ts + DomPortal parentless node validation.

func checkNotNilPortal(p Any) {
	if isNilPortal(p) {
		panic("gx/portal: must provide a portal to attach")
	}
}

func checkNotNilOutlet(h Outlet) {
	if isNilOutlet(h) {
		panic("gx/portal: attempting to attach a portal to a nil PortalOutlet")
	}
}

func checkPortalNotAlreadyAttached(h Outlet) {
	if !isNilOutlet(h) && h.HasAttached() {
		panic("gx/portal: host already has a portal attached")
	}
}

func checkOutletNotDisposed(disposed bool) {
	if disposed {
		panic("gx/portal: this PortalOutlet has already been disposed")
	}
}

func checkPortalIsAttached(attached bool) {
	if !attached {
		panic("gx/portal: attempting to detach a portal that is not attached to a host")
	}
}

func checkKnownPortalType() {
	panic("gx/portal: attempting to attach an unknown Portal type (Outlet accepts ComponentPortal, TemplatePortal, or NodePortal)")
}

func checkNodePortalHasParent(err error) {
	if err != nil {
		panic("gx/portal: NodePortal content must be attached to a parent node")
	}
}
