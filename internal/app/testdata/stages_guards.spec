# Small single-file mutation guards for internal/app/stages.go (larger topic specs live alongside).
pkg ./internal/app/
run ^(TestBuildStages_StageOrder|TestBuildStages_ExtractedRepairUsesThePipelinesRepairStage|TestBuildStages_QuickCheckSeesThePipelinesUnpackStage|TestBuildStages_PointersSameAsSlice|TestBuildStages_UnwantedCleanupReadsLiveSettings|TestBuildStages_BadExtraPar2Params|TestBuildStages_BadExtraUnrarParams|TestBuildStages_DisallowedExtraUnrarParams|TestBuildStages_QuickCheckDefaultEnabled|TestBuildStages_SkipQuickCheckDisablesStage|TestBuildStages_UnpackEnabledByEnableUnrar|TestBuildStages_UnpackEnabledByEnable7zip|TestBuildStages_UnpackEnabledByEnableFileJoin|TestBuildStages_UnpackDisabledByDefault|TestBuildStages_SampleCleanupEnabledByIgnoreSamples|TestBuildStages_DeobfuscateEnabledByConfig|TestBuildStages_Par2CleanupEnabledByConfig|TestBuildStages_Par2CleanupDisabledByDefault|TestBuildStages_ProbeHasNoEffectOnEnablement)$

# --- extracted_repair_wiring ---
# A second repair stage of its own would not see a runtime change to the
# repair settings.

[extracted_repair gets a repair stage of its own]
file internal/app/stages.go
run TestBuildStages_ExtractedRepairUsesThePipelinesRepairStage|TestBuildStages_StageOrder
--- anchor
	extractedRepairStage := postproc.NewExtractedRepairStage(repairStage)
--- replace
	extractedRepairStage := postproc.NewExtractedRepairStage(postproc.NewRepairStage())
--- end

# Not in the pipeline, the deferred sets are never verified after unpack.

[extracted_repair is not in the pipeline]
file internal/app/stages.go
run TestBuildStages_ExtractedRepairUsesThePipelinesRepairStage|TestBuildStages_StageOrder
--- anchor
	stages = append(stages, extractedRepairStage)
--- replace
	_ = extractedRepairStage
--- end

# --- quickcheck_unpack_wiring ---
# Unwired, quickcheck can never see that unpack will run, so it never records
# Unidentified and every Layout B post fails its repair again.

[quickcheck is not given the unpack stage]
file internal/app/stages.go
run TestBuildStages_QuickCheckSeesThePipelinesUnpackStage
--- anchor
	qcStage.Unpack = unpackStage
--- replace
--- end

# --- unwanted_stage_wiring ---

[the stage reads a frozen copy of the settings]
file internal/app/stages.go
run TestBuildStages_
--- anchor
	unwantedStage := postproc.NewUnwantedCleanupStage(func() (unwanted.Rules, error) {
		return cfg.GetDownloads().UnwantedRules()
	})
--- replace
	frozen, frozenErr := cfg.GetDownloads().UnwantedRules()
	unwantedStage := postproc.NewUnwantedCleanupStage(func() (unwanted.Rules, error) {
		return frozen, frozenErr
	})
--- end
