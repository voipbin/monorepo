package request

// ProxyDataRecordingFileMovePost is
// the request struct for
// /proxy/recording_file_move POST
type ProxyDataRecordingFileMovePost struct {
	Filenames []string `json:"filenames,omitempty"`
}
