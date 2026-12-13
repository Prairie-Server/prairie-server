# Video picture check

The `check_video_picture` scheduled task looks for video files whose picture is broken even
though they probe and play. Encoders can write such files, for example a bad hardware AV1
encode that zeroes the chroma planes. The task records what it finds on `media_files`. It
never changes or deletes media.

## What runs

At startup and every hour, the task samples three frames (at 10%, 50% and 85% of the
duration) from files added or re-probed in the last 72 hours. A manual run from the admin
tasks page checks the whole library. Only files longer than 60 seconds with a real video
track are checked. Cover art tracks (MJPEG, PNG and similar) are skipped. A file is checked
again only when its size or modification time changes.

Sampling uses `internal/mediasample` (ffmpeg `signalstats` on frames scaled to 160 px wide
and normalized to 8-bit 4:2:0). It runs one ffmpeg thread at background priority, with a
120 second limit per file. After 8 timeouts in a row the run stops, because the storage is
probably stalled.

## Issues

| `picture_issue` | Meaning |
| --- | --- |
| `flat_chroma` | In more than half of the frames with chroma stats, the U and V planes have almost no spread (max − min ≤ 6) and sit far from neutral (more than 40 from 128). The picture shows a solid green or magenta tint. Black-and-white films sit near 128 and are not flagged. |

`picture_issue_detail` holds a short English explanation, for example
`green: 3/3 sampled frames have flat chroma (U avg 0.0, V avg 0.0)`.

## Columns

`picture_checked_at`, `picture_check_size` and `picture_check_modified_at` record when the
check ran and which version of the file it read. A result applies only while
`picture_check_size = file_size` and `picture_check_modified_at` matches `file_modified_at`.
The write is guarded on those values, so a file that changes during the check is not
recorded. A file that times out or that ffmpeg can't read is not recorded either; it is
tried again on the next run.
