pkg ./internal/directunpack/
run TestDirectUnpack_FailedSetLeavesNothingInTheJobDir|TestDirectUnpack_AbortedSetLeavesNothingInTheJobDir|TestDirectUnpack_FailedSetReextractedFlatHasNoDuplicate|TestDirectUnpack_SucceededSetIsPublishedToTheJobDir|TestDirectUnpack_FlatCollisionWithTheJobDirIsRenamed

# A set is extracted into a staging directory and published into the job
# directory only when it succeeds (#855). The publish/cleanup steps themselves
# are pinned in internal/unpack/testdata/extract_staged.spec; these mutations
# pin DirectUnpack's stage root and extracted-file path reporting.

[DirectUnpack extracts into the job directory instead of the stage]
file internal/directunpack/directunpack.go
--- anchor
	root, err := os.OpenRoot(stageDir)
--- replace
	root, err := os.OpenRoot(d.extractDir)
--- end

[ExtractedFiles lists names relative to the job directory]
file internal/directunpack/directunpack.go
--- anchor
			extractedFiles = append(extractedFiles, filepath.Join(d.extractDir, rel))
--- replace
			extractedFiles = append(extractedFiles, rel)
--- end
