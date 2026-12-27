pkg ./internal/app/
run Test(Enqueue_AfterAFinalizeThatCouldNotRemoveTheJob_AdmitsNoSecondRun|Enqueue_AfterACancelledRun_AdmitsNoSecondRun|PostProcAdmissions_EndedForgetsACollectedJob)$

# An instance whose post-processing admission has ended is not admitted again:
# release records the ended instance and cleans up collected jobs. (admit's own
# ended check is pinned in stall_after_admission.spec.)

[release records no ended admission]
file internal/app/postproc_admission.go
--- anchor
	a.ended[key] = runtime.AddCleanup(j, a.forgetEnded, key)
--- replace
	_ = key
--- end

[the record of a collected job is never dropped]
file internal/app/postproc_admission.go
--- anchor
	delete(a.ended, key)
--- replace
	_ = key
--- end
