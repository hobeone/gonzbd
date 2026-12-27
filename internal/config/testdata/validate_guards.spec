# Small single-file mutation guards for internal/config/validate.go (larger topic specs live alongside).
pkg ./internal/config/
run ^(TestCategoryConfig_validate_RejectsFlatDir|TestConfigValidate_NamesFlatCategory|TestReplaceStrings_RefusedOnSetAndLoad)$

# --- category_flat_dir ---

[the trailing-star refusal is removed]
file internal/config/validate.go
run TestCategoryConfig_validate_RejectsFlatDir|TestConfigValidate_NamesFlatCategory
--- anchor
	if before, ok := strings.CutSuffix(c.Dir, "*"); ok {
--- replace
	if before, ok := "", false; ok {
--- end

# --- replace_strings ---
# Both replacement strings are refused when they hold a separator or NUL,
# through Set and Load alike (both run Validate).

[replace_illegal_with is not checked]
file internal/config/validate.go
run ^TestReplaceStrings_RefusedOnSetAndLoad$
--- anchor
	if err := fsutil.CheckReplacement(d.ReplaceIllegalWith); err != nil {
--- replace
	if err := fsutil.CheckReplacement(d.ReplaceIllegalWith); false && err != nil {
--- end

[replace_spaces_with is not checked]
file internal/config/validate.go
run ^TestReplaceStrings_RefusedOnSetAndLoad$
--- anchor
	if err := fsutil.CheckReplacement(d.ReplaceSpacesWith); err != nil {
--- replace
	if err := fsutil.CheckReplacement(d.ReplaceSpacesWith); false && err != nil {
--- end
