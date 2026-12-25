pkg ./internal/app/
run ^TestRunMetricsPush_EmitsQueueUpdatedOnInFlightChangeAtZeroSpeed$

[runMetricsPush ignores inFlightChanged at zero speed]
file internal/app/events.go
--- anchor
			if speed > 0 || inFlightChanged {
--- replace
			if speed > 0 || (false && inFlightChanged) {
--- end

[runMetricsPush never updates prevInFlight]
file internal/app/events.go
--- anchor
			inFlightChanged := !maps.Equal(inFlight, prevInFlight)
			prevInFlight = inFlight
--- replace
			inFlightChanged := !maps.Equal(inFlight, prevInFlight)
--- end
