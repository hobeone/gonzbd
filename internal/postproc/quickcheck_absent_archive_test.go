package postproc

import (
	"hash/crc32"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/hobeone/gonzbd/internal/job"
	"github.com/hobeone/gonzbd/internal/job/jobtest"
	"github.com/hobeone/gonzbd/internal/par2"
	"github.com/hobeone/gonzbd/internal/types"
)

// A release can carry a par2 set made over an archive that was never posted:
// the poster par2'd a RAR, then uploaded what it holds as loose files with a
// par2 set of their own. The first set's one entry (Real.Name.rar) matches
// nothing delivered, and with no recovery blocks for it repair can only fail.
//
// absentArchiveJob is that post: data.bin delivered with its own par2
// set (test/fixtures/par2/data.par2), beside layout_a's Real.Name.par2, which
// protects Real.Name.rar and is held with no recovery volume.
func absentArchiveJob(t *testing.T, extra ...deliveredFile) (*Job, string) {
	t.Helper()
	delivered := append([]deliveredFile{{name: "data.bin", data: fixtureBytes(t, "", "data.bin")}}, extra...)
	j, dir := deliveredJob(t, "layout_a", []string{"Real.Name.par2"}, delivered)
	copyToDir(t, par2LayoutFixture("", "data.par2"), dir)
	return j, dir
}

// The release above is intact: every delivered file is verified by the set
// that protects it, and the other set protects a file nobody posted. Repair
// must not be asked to rebuild an archive for which it has no data.
func TestQuickCheck_SetForAnArchiveNobodyPostedDoesNotFailTheJob(t *testing.T) {
	t.Parallel()

	job, _ := absentArchiveJob(t)
	qc, repair, _ := layoutStages()

	stageErrs := runStages(t, job, qc, repair)

	if len(stageErrs) != 0 {
		t.Errorf("stage errors = %v, want none", stageErrs)
	}
	if job.ParError {
		t.Error("ParError = true: a par2 set for an archive that was never posted failed an intact job")
	}
	if job.quickCheck != QuickCheckClean {
		t.Errorf("QuickCheck = %s, want clean: every par2-tracked file that was delivered verified", job.quickCheck)
	}
	if !job.par2Absent("Real.Name") {
		t.Errorf("absentPar2Sets = %v, want it to name Real.Name", job.absentPar2Sets)
	}
}

// The same set stays a failure when a delivered file could be the archive:
// d8f7a6.rar is Real.Name.rar damaged inside its first 16 KB under an
// obfuscated name, which matches no entry and is exactly what the recovery
// volume repairs (Layout A).
func TestQuickCheck_DeliveredFileNothingClaimedKeepsTheArchiveSetRepaired(t *testing.T) {
	t.Parallel()

	job, dir := absentArchiveJob(t, deliveredFile{name: "d8f7a6.rar", data: fixtureBytes(t, "layout_a", "d8f7a6.rar")})
	copyToDir(t, par2LayoutFixture("layout_a", "Real.Name.vol0+2.par2"), dir)
	qc, repair, _ := layoutStages()

	stageErrs := runStages(t, job, qc, repair)

	if job.par2Absent("Real.Name") {
		t.Fatal("Real.Name was recorded absent although a delivered file nothing claimed could be its archive")
	}
	if job.quickCheck != QuickCheckDamaged {
		t.Fatalf("QuickCheck = %s, want damaged", job.quickCheck)
	}
	if job.ParError {
		t.Fatalf("ParError = true; the recovery volume covers the damage. stage errors: %v", stageErrs)
	}
	if _, err := os.Stat(filepath.Join(dir, "Real.Name.rar")); err != nil {
		t.Errorf("repair did not reconstruct Real.Name.rar: %v", err)
	}
}

// A post whose NZB lists only par2 files delivers nothing a set claims, so
// nothing verifies what was delivered, and "absent" would read as a job whose
// files were checked. Real.Name.vol0+2.par2 is the one delivered file, and the
// manifest names it, so the judgement is reached (an empty manifest would end
// quickcheck before it).
func TestQuickCheck_ArchiveSetAloneIsNotAbsent(t *testing.T) {
	t.Parallel()

	job, _ := deliveredJob(t, "layout_a", []string{"Real.Name.par2"},
		[]deliveredFile{{name: "Real.Name.vol0+2.par2", data: fixtureBytes(t, "layout_a", "Real.Name.vol0+2.par2")}})
	qc, repair, _ := layoutStages()

	runStages(t, job, qc, repair)

	if job.par2Absent("Real.Name") {
		t.Error("Real.Name was recorded absent with no other set claiming any delivered file")
	}
	if job.quickCheck == QuickCheckClean {
		t.Error("QuickCheck = clean for a job that delivered no data file")
	}
}

// Only an archive is judged absent. A set whose missing entry is an ordinary
// file lost something the release held, and repair must say so.
func TestQuickCheck_SetForAMissingPlainFileIsNotAbsent(t *testing.T) {
	t.Parallel()

	job, dir := absentArchiveJob(t)
	copyToDir(t, par2LayoutFixture("layout_b", "feature.par2"), dir)
	qc, repair, _ := layoutStages()

	runStages(t, job, qc, repair)

	if job.par2Absent("feature") {
		t.Error("feature was recorded absent, but its missing entry feature.bin is not an archive")
	}
	if !job.ParError {
		t.Error("ParError = false: feature.bin is missing and nothing can rebuild it")
	}
}

// A job that lost articles is not one whose missing archive was simply never
// posted: the archive may be what failed to download. gone.bin here is a file
// of the NZB whose only article failed, so it was never delivered.
func TestQuickCheck_FailedArticleKeepsTheArchiveSetRepaired(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	copyToDir(t, par2LayoutFixture("layout_a", "Real.Name.par2"), dir)
	copyToDir(t, par2LayoutFixture("", "data.par2"), dir)
	data := fixtureBytes(t, "", "data.bin")
	if err := os.WriteFile(filepath.Join(dir, "data.bin"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	j := job.New("failed-article", "failed-article.nzb", job.Policy{})
	if err := j.AttachContent(job.NewManifest([]job.JobFile{
		{Subject: "data.bin", Bytes: int64(len(data)), Articles: []job.JobArticle{{ID: "d@t", Bytes: len(data)}}},
		{Subject: "gone.bin", Bytes: 100, Articles: []job.JobArticle{{ID: "g@t", Bytes: 100}}},
	})); err != nil {
		t.Fatal(err)
	}
	if err := j.RecordFileFilename(0, j.Name(), "data.bin"); err != nil {
		t.Fatal(err)
	}
	jobtest.SeedFileCRC(t, j, 0, crc32.ChecksumIEEE(data))
	if err := j.MarkArticleFailed(1, job.WholeArticle); err != nil {
		t.Fatal(err)
	}
	pj := &Job{Job: j, DownloadDir: dir, FinalDir: dir, PP: types.PPDelete}
	qc, repair, _ := layoutStages()

	runStages(t, pj, qc, repair)

	if j.FailedBytes() == 0 {
		t.Fatal("the fixture failed no article, so it cannot show the gate")
	}
	if pj.par2Absent("Real.Name") {
		t.Error("Real.Name was recorded absent for a job with a failed article")
	}
}

// Skipping the absent set is repair's own act, not only quickcheck's verdict:
// where another set has damage to repair, repair runs, and must still leave the
// set for the missing archive alone. data.bin is delivered with one byte wrong
// and data.vol000+102.par2 holds the blocks that rebuild it.
func TestRepair_SkipsAnAbsentSetWhileRepairingTheOthers(t *testing.T) {
	t.Parallel()

	good := fixtureBytes(t, "", "data.bin")
	damaged := slices.Clone(good)
	damaged[len(damaged)/2] ^= 0xFF
	job, dir := absentArchiveJob(t)
	if err := os.WriteFile(filepath.Join(dir, "data.bin"), damaged, 0o644); err != nil {
		t.Fatal(err)
	}
	jobtest.SeedFileCRC(t, job.Job, 0, crc32.ChecksumIEEE(damaged))
	copyToDir(t, par2LayoutFixture("", "data.vol000+102.par2"), dir)
	qc, repair, _ := layoutStages()

	stageErrs := runStages(t, job, qc, repair)

	if job.quickCheck != QuickCheckDamaged {
		t.Fatalf("QuickCheck = %s, want damaged: the fixture must send the job through repair", job.quickCheck)
	}
	if !job.par2Absent("Real.Name") {
		t.Fatalf("absentPar2Sets = %v, want it to name Real.Name", job.absentPar2Sets)
	}
	if job.ParError {
		t.Errorf("ParError = true; data.bin is repairable and Real.Name is not repair's to attempt. stage errors: %v", stageErrs)
	}
	got, err := os.ReadFile(filepath.Join(dir, "data.bin"))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, good) {
		t.Error("data.bin was not repaired")
	}
}

// absentArchiveSets judges from the assessment alone, so its edges are pinned
// on synthetic ones.
func TestAbsentArchiveSets(t *testing.T) {
	t.Parallel()

	const mb = 1 << 20
	desc := func(name, set string, size uint64, hash byte) par2.FileDesc {
		return par2.FileDesc{FileName: name, Set: set, FileSize: size, Hash16k: [16]byte{hash}}
	}
	rar := desc("Real.Name.rar", "archive", 100*mb, 1)
	rar2 := desc("Real.Name.r00", "archive", mb, 2)
	plain := desc("feature.bin", "archive", 10*mb, 3)
	undescribed := par2.FileDesc{FileName: "<undescribed par2 file 2>", Set: "archive", Undescribed: true}
	data := desc("data.bin", "data", 100*mb, 4)
	small := desc("sample.mkv", "data", 10*mb, 5)
	sameRAR := desc("data.rar", "data", 100*mb, 1) // the first-16 KB hash and length of rar

	for _, tc := range []struct {
		name  string
		files []par2.Identified
		un    []par2.FileDesc
		extra []string
		want  []string
	}{
		{"archive set beside a set that claims the data",
			[]par2.Identified{{OnDisk: "data.bin", Desc: data}}, []par2.FileDesc{rar}, nil, []string{"archive"}},
		{"every entry of the set is an archive",
			[]par2.Identified{{OnDisk: "data.bin", Desc: data}}, []par2.FileDesc{rar, rar2}, nil, []string{"archive"}},
		{"one entry is not an archive",
			[]par2.Identified{{OnDisk: "data.bin", Desc: data}}, []par2.FileDesc{rar, plain}, nil, nil},
		{"a delivered file no entry claimed",
			[]par2.Identified{{OnDisk: "data.bin", Desc: data}}, []par2.FileDesc{rar}, []string{"stray"}, nil},
		{"nothing delivered is claimed by another set",
			nil, []par2.FileDesc{rar}, nil, nil},
		{"nothing delivered, and no sizes recorded to compare",
			nil, []par2.FileDesc{desc("Real.Name.rar", "archive", 0, 1)}, nil, nil},
		{"an undescribed entry has no name to judge",
			[]par2.Identified{{OnDisk: "data.bin", Desc: data}}, []par2.FileDesc{rar, undescribed}, nil, nil},
		{"the set also holds an entry that was delivered",
			[]par2.Identified{
				{OnDisk: "data.bin", Desc: data},
				{OnDisk: "data.bin", Desc: desc("data.bin", "archive", 100*mb, 4)},
			}, []par2.FileDesc{rar}, nil, nil},
		// The release's payload was never in the NZB: a sample's own set is
		// all that was delivered.
		{"delivered entries cover a tenth of the archive",
			[]par2.Identified{{OnDisk: "sample.mkv", Desc: small}}, []par2.FileDesc{rar}, nil, nil},
		{"delivered entries cover just under the threshold",
			[]par2.Identified{{OnDisk: "data.bin", Desc: desc("data.bin", "data", 94*mb, 4)}}, []par2.FileDesc{rar}, nil, nil},
		{"delivered entries cover the threshold",
			[]par2.Identified{{OnDisk: "data.bin", Desc: desc("data.bin", "data", 95*mb, 4)}}, []par2.FileDesc{rar}, nil, []string{"archive"}},
		// A second set over a RAR another set already claimed: its entry is
		// unmatched, but the file is on disk.
		{"an entry has the content of a delivered one",
			[]par2.Identified{{OnDisk: "data.rar", Desc: sameRAR}}, []par2.FileDesc{rar}, nil, nil},
	} {
		// No assembled-file list, so every identified entry counts as
		// delivered (par2.Assessment.Undelivered).
		a := par2.Assessment{ID: par2.Identification{Files: tc.files, Unaccounted: tc.un, Unclaimed: tc.extra}}
		got := absentArchiveSets(a)
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s: absentArchiveSets = %v, want %v", tc.name, got, tc.want)
		}
	}
}
