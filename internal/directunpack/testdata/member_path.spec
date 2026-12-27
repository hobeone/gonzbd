pkg ./internal/directunpack/
run TestDirectUnpacker_ExtractMember

[DirectUnpack drops the member step's error]
file internal/directunpack/directunpack.go
--- anchor
	if _, _, err := unpack.ExtractMember(ctx, root, root.Name(), fh, entry, d.unpackOptions(), d.log); err != nil {
--- replace
	if _, _, err := unpack.ExtractMember(ctx, root, root.Name(), fh, entry, d.unpackOptions(), d.log); err != nil && false {
--- end

[DirectUnpack does not pass flat_unpack to the member step]
file internal/directunpack/directunpack.go
--- anchor
		OneFolder:        d.opts.OneFolder,
--- replace
		OneFolder:        false,
--- end

[DirectUnpack does not pass overwrite_files to the member step]
file internal/directunpack/directunpack.go
--- anchor
		OverwriteFiles:   d.opts.OverwriteFiles,
--- replace
		OverwriteFiles:   true,
--- end
