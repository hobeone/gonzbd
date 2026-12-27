pkg ./internal/job/
run ^(TestNewManifestFromArticles_RefusesAnArticleCountTheTableDoesNotHave|TestAttachArticles_RefusesAManifestFromAnotherTable|TestDecodeArticles_RefusesAnUnfetchableMessageID)$

[the article-count check is dropped from the constructor]
file internal/job/manifest.go
--- anchor
	if want := ft.TotalArticles(); len(articles) != want {
--- replace
	if want := ft.TotalArticles(); false && len(articles) != want {
--- end

[the article-count check refuses only a short list]
file internal/job/manifest.go
--- anchor
	if want := ft.TotalArticles(); len(articles) != want {
--- replace
	if want := ft.TotalArticles(); len(articles) < want {
--- end

[the article-count check refuses only a long list]
file internal/job/manifest.go
--- anchor
	if want := ft.TotalArticles(); len(articles) != want {
--- replace
	if want := ft.TotalArticles(); len(articles) > want {
--- end

[the Message-ID re-check is dropped from DecodeArticles]
file internal/job/manifest.go
--- anchor
		if !nzb.MessageIDIsFetchable(a.ID) {
--- replace
		if !nzb.MessageIDIsFetchable(a.ID) && false {
--- end
