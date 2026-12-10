package apiversion

// RequestTransform is an OPTIONAL capability a VersionChange may implement when
// an older client's read request cannot be served safely under the newer
// server's semantics. Interceptor evaluates it after next succeeds so inner
// authz, entitlement, and access refusals are never masked; handlers may also
// invoke it directly after their access gates to skip storage reads.
// Implementations must return nil for methods and request shapes they do not
// target.
type RequestTransform interface {
	TransformRequest(method string, req any) error
}

// ApplyRequest runs, in newest→oldest order, every change whose Version() is
// strictly newer than resolved and that implements RequestTransform. The first
// non-nil error stops the chain and is returned to the caller.
func (c *Changes) ApplyRequest(method string, req any, resolved Version) error {
	for i := len(c.changes) - 1; i >= 0; i-- {
		ch := c.changes[i]
		if !c.reg.Newer(ch.Version(), resolved) {
			continue
		}
		if rt, ok := ch.(RequestTransform); ok {
			if err := rt.TransformRequest(method, req); err != nil {
				return err
			}
		}
	}
	return nil
}
