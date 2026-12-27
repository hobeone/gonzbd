pkg ./internal/app/
run TestRegisterFile_EvictedAfterCountRecordsFilename$

# An eviction between registerFile's count of the file's unfinished articles
# and its recording of the file's filename must still record and persist the
# filename via the dirty mark (#854). (RecordFileFilename's own evicted-job
# path is pinned in internal/job/testdata/record_filename_evicted.spec.)

[the dirty mark skipped]
file internal/app/pipeline.go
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
