# Small single-file mutation guards for internal/app/ingest.go (larger topic specs live alongside).
pkg ./internal/app/
run ^(TestSeedJobFiles_WritesTheStructure|TestBuildIngestJob_PolicyMatchesPolicyFromPP|TestBuildIngestJob_ClampsAnOutOfRangePP)$

# --- ingest_fetch_policy ---
# BuildIngestJob takes its fetch policy from the FileTable, the one classifier
# of recovery volumes. With the read neutered no file is held, so every file
# stays FetchAlways.

[ingest never holds a recovery volume]
file internal/app/ingest.go
run TestSeedJobFiles_WritesTheStructure
--- anchor
		if onDemandPar2 && j.Files().IsPar2Recovery(fi) {
--- replace
		if onDemandPar2 && j.Files().IsPar2Recovery(fi) && false {
--- end

# --- ingest_policy_from_pp ---
# BuildIngestJob's Policy construction reverting to the hand-rolled struct
# literal that #653 replaced, which left Verify at its zero value (false)
# for every pp, including pp>=1 where job.PolicyFromPP sets it true.

[BuildIngestJob stops using the canonical job.PolicyFromPP translator]
file internal/app/ingest.go
run TestBuildIngestJob_PolicyMatchesPolicyFromPP$
--- anchor
	j := job.New(id, name, pp.Policy())
--- replace
	j := job.New(id, name, job.Policy{Repair: pp.Int() >= types.PPRepair, Unpack: pp.Int() >= types.PPUnpack, Delete: pp.Int() >= types.PPDelete})
--- end

# --- ingest_pp_clamp ---

[BuildIngestJob takes an out-of-range pp as download-only instead of saturating it]
file internal/app/ingest.go
run TestBuildIngestJob_ClampsAnOutOfRangePP$
--- anchor
	pp := job.ClampPP(level)
--- replace
	pp := job.ClampPP(level)
	if level > 3 {
		pp = job.ClampPP(0)
	}
--- end
