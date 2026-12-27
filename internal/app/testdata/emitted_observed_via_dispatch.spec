pkg ./internal/app/
run TestHandleArticlesUnwritten_ReturnsTheArticlesToOutstanding|TestHandleArticlesUnwritten_ClearsTheBitsOfAnEvictedJob|TestPipeline_HandleFailureResult|TestPipeline_HandleSuccessResult|TestHandleResult_DropsAResultFetchedForAnEarlierInstance|TestHandlers_ActOnTheResultsOwnInstance|TestHandleSuccessResult_ReturnsTheArticleWhenTheFileCannotBeRegistered

[an evicted job's emitted clear neutered]
file internal/job/content.go
--- anchor
		j.progress.emitted.Clear(artIdx)
--- replace
		_ = artIdx
--- end
