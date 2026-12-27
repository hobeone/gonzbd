# Small single-file mutation guards for internal/history/db.go (larger topic specs live alongside).
pkg ./internal/history/
run ^(TestOpen_DoesNotVacuum|TestOpen_TakesTheWriteLockAtBegin|TestOpen_ReadOnlyError_Migrated|TestOpen_PreservesUserVersion)$

# --- no_startup_vacuum ---

[a startup VACUUM reintroduced after migrations]
file internal/history/db.go
run TestOpen_DoesNotVacuum
--- anchor
	if _, err := provider.Up(ctx); err != nil {
		return nil, errors.Join(fmt.Errorf("history: run migrations: %w", err), sqlDB.Close())
	}
--- replace
	if _, err := provider.Up(ctx); err != nil {
		return nil, errors.Join(fmt.Errorf("history: run migrations: %w", err), sqlDB.Close())
	}

	if _, err := sqlDB.ExecContext(ctx, "VACUUM"); err != nil {
		return nil, errors.Join(fmt.Errorf("history: VACUUM: %w", err), sqlDB.Close())
	}
--- end

# --- txlock_immediate ---

[the _txlock=immediate DSN parameter dropped]
file internal/history/db.go
run TestOpen_TakesTheWriteLockAtBegin
--- anchor
	dsn := path + "?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=synchronous(FULL)&_txlock=immediate"
--- replace
	dsn := path + "?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=synchronous(FULL)"
--- end

[the DSN keeping the parameter but selecting deferred]
file internal/history/db.go
run TestOpen_TakesTheWriteLockAtBegin
--- anchor
&_txlock=immediate"
--- replace
&_txlock=deferred"
--- end

# --- user_version_writability ---

[the writability check's write-error guard neutered]
file internal/history/db.go
run TestOpen_ReadOnlyError_Migrated|TestOpen_PreservesUserVersion
--- anchor
	if _, err := sqlDB.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", userVersion)); err != nil {
--- replace
	if _, err := sqlDB.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", userVersion)); err != nil && false {
--- end

[the round-trip write mutates the value instead of restoring it]
file internal/history/db.go
run TestOpen_ReadOnlyError_Migrated|TestOpen_PreservesUserVersion
--- anchor
	if _, err := sqlDB.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", userVersion)); err != nil {
--- replace
	if _, err := sqlDB.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", userVersion+1)); err != nil {
--- end
