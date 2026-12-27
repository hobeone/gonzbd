# Small single-file mutation guards for internal/app/pipeline.go (larger topic specs live alongside).
pkg ./internal/app/
run ^(TestPipeline_HandleFailureResult_UnregisterableFileIsNotForwarded|TestRegisterFile_EvictedAfterCountRecordsFilename)$

# --- failure_unregistered_file ---
# A permanent failure whose file cannot be registered goes back to the
# dispatch pool instead of reaching the assembler, which would raise a
# retryable "resolve" write fault and stall the job (#859).

[the failure is still marked and forwarded after the article is returned]
file internal/app/pipeline.go
run TestPipeline_HandleFailureResult_UnregisterableFileIsNotForwarded
--- anchor
		if !p.registerForResult(res, "a permanent failure") {
			return
		}
--- replace
		_ = p.registerForResult(res, "a permanent failure")
--- end

[a failed registration is logged and ignored, as before the fix]
file internal/app/pipeline.go
run TestPipeline_HandleFailureResult_UnregisterableFileIsNotForwarded
--- anchor
		"job", res.JobID(), "fileidx", res.FileIdx, "msgid", res.MessageID, "err", err)
	p.clearEmitted(res)
	return false
--- replace
		"job", res.JobID(), "fileidx", res.FileIdx, "msgid", res.MessageID, "err", err)
	return true
--- end

# --- register_evict_window ---
# An eviction between registerFile's count of the file's unfinished articles
# and its recording of the file's filename must still record and persist the
# filename via the dirty mark (#854). (RecordFileFilename's own evicted-job
# path is pinned in internal/job/testdata/record_filename_evicted.spec.)

[the dirty mark skipped]
file internal/app/pipeline.go
run TestRegisterFile_EvictedAfterCountRecordsFilename$
--- anchor
		if p.markDirty != nil {
			p.markDirty(j, fileIdx)
		}
	}
	p.fileInfo[key] = fileEntry{info: info, j: j}
--- replace
	}
	p.fileInfo[key] = fileEntry{info: info, j: j}
--- end
