# Small single-file mutation guards for internal/notifier/email.go (larger topic specs live alongside).
pkg ./internal/notifier/
run ^(TestSetConnDeadline|TestFinishSend_StopsAtTheRefusedRecipient)$

# --- conn_deadline ---
# The SMTP connection takes the context's deadline, or smtpOperationTimeout
# from now when the context has none.

[the context's deadline is ignored]
file internal/notifier/email.go
run ^TestSetConnDeadline$
--- anchor
	if dl, ok := ctx.Deadline(); ok {
--- replace
	if dl, ok := ctx.Deadline(); false && ok {
--- end

[the fallback deadline is not applied]
file internal/notifier/email.go
run ^TestSetConnDeadline$
--- anchor
		_ = conn.SetDeadline(time.Now().Add(smtpOperationTimeout))
--- replace
		_ = conn.SetDeadline(time.Now())
--- end

# --- finish_send ---
# finishSend stops at a refused recipient, names it, sends no DATA, and
# still QUITs the connection.

[a refused recipient is skipped]
file internal/notifier/email.go
run ^TestFinishSend_StopsAtTheRefusedRecipient$
--- anchor
			return fmt.Errorf("email: RCPT TO %s: %w", to, err)
--- replace
			_ = err
--- end

[the connection is not QUIT]
file internal/notifier/email.go
run ^TestFinishSend_StopsAtTheRefusedRecipient$
--- anchor
		_ = c.Quit()
--- replace
		_ = c.Noop()
--- end
