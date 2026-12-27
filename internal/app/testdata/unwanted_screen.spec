pkg ./internal/app/
run TestScreenUnwanted$

[a stale state survives the check]
file internal/app/unwanted.go
--- anchor
	hdr.Unwanted = unwanted.StateNone
--- replace
	_ = unwanted.StateNone
--- end

[the fail action records a block the user's resume approves, not a filing owed]
file internal/app/unwanted.go
--- anchor
		hdr.Unwanted = unwanted.StateFailOwed
--- replace
		hdr.Unwanted = unwanted.StateBlocked
--- end

[a rules error lets the job through]
file internal/app/unwanted.go
--- anchor
		return "", fmt.Errorf("unwanted-extension check: %w", err)
--- replace
		return "", nil
--- end
