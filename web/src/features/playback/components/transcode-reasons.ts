// A media server names each reason for transcoding with a code such as
// "VideoCodecNotSupported". These are the codes its API documents, in words;
// a code from a newer server is split into words instead of being hidden.
const REASON_WORDS: Readonly<Record<string, string>> = {
  ContainerNotSupported: "container not supported",
  VideoCodecNotSupported: "video codec not supported",
  AudioCodecNotSupported: "audio codec not supported",
  SubtitleCodecNotSupported: "subtitle format not supported",
  AudioIsExternal: "audio is in a separate file",
  SecondaryAudioNotSupported: "second audio track not supported",
  VideoProfileNotSupported: "video profile not supported",
  VideoLevelNotSupported: "video level not supported",
  VideoResolutionNotSupported: "resolution too high",
  VideoBitDepthNotSupported: "video bit depth not supported",
  VideoFramerateNotSupported: "frame rate not supported",
  RefFramesNotSupported: "too many reference frames",
  AnamorphicVideoNotSupported: "anamorphic video not supported",
  InterlacedVideoNotSupported: "interlaced video not supported",
  AudioChannelsNotSupported: "too many audio channels",
  AudioProfileNotSupported: "audio profile not supported",
  AudioSampleRateNotSupported: "audio sample rate not supported",
  AudioBitDepthNotSupported: "audio bit depth not supported",
  ContainerBitrateExceedsLimit: "bitrate over the limit",
  VideoBitrateNotSupported: "video bitrate too high",
  AudioBitrateNotSupported: "audio bitrate too high",
  UnknownVideoStreamInfo: "video details unknown",
  UnknownAudioStreamInfo: "audio details unknown",
  DirectPlayError: "direct play failed",
  VideoRangeTypeNotSupported: "HDR format not supported",
  VideoCodecTagNotSupported: "video codec tag not supported",
  StreamCountExceedsLimit: "too many streams in the file",
  VideoRotationNotSupported: "video rotation not supported",
};

export const KNOWN_TRANSCODE_REASONS: readonly string[] =
  Object.keys(REASON_WORDS);

export function transcodeReasonText(code: string): string {
  return (
    REASON_WORDS[code] ??
    code.replaceAll(/([a-z\d])([A-Z])/gu, "$1 $2").toLowerCase()
  );
}
