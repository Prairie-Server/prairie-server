package imageutil

// imageInputFormatWhitelist lists the FFmpeg demuxers the AVIF encoders may
// use to read their temporary still-image input. The encoders pass it with an
// explicit -format_whitelist, which tells fspath.CommandContext not to apply
// its media-container whitelist (video and audio containers only). That
// whitelist rejects every image demuxer, so without this list each artwork
// encode fails with "Format not on whitelist". "mov" covers AVIF and HEIF
// sources.
const imageInputFormatWhitelist = "webp_pipe,png_pipe,jpeg_pipe,bmp_pipe,tiff_pipe,gif,jpegxl_pipe,mov"

// imageInputArgs returns the FFmpeg arguments that open path as a local
// still-image input.
func imageInputArgs(path string) []string {
	return []string{
		"-protocol_whitelist", "file",
		"-format_whitelist", imageInputFormatWhitelist,
		"-i", path,
	}
}
