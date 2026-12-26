pkg ./internal/api/
run ^(TestRequestScheme_RepeatedForwardingLines|TestCallerLevel_RepeatedForwardedForLine)$

[the cookie gate reads X-Forwarded-For from its first line only]
file internal/config/trust.go
--- anchor
		XForwardedFor: joinedValues(h, "X-Forwarded-For"),
--- replace
		XForwardedFor: h.Get("X-Forwarded-For"),
--- end

[requestScheme reads proto= from the first Forwarded line only]
file internal/config/trust.go
--- anchor
		for _, proto := range forwardedProtos(r.Header) {
--- replace
		for _, proto := range forwardedProtos(http.Header{"Forwarded": {r.Header.Get("Forwarded")}}) {
--- end

[requestScheme reads X-Forwarded-Proto/X-Forwarded-Scheme from the first line only]
file internal/config/trust.go
--- anchor
	for _, line := range h.Values(name) {
--- replace
	for _, line := range []string{h.Get(name)} {
--- end
