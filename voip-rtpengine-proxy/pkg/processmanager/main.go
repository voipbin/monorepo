package processmanager

//go:generate mockgen -source=main.go -destination=mock_main.go -package=processmanager

// ProcessManager manages tcpdump processes for RTP capture.
type ProcessManager interface {
	// Exec starts a new tcpdump process with the given BPF filter parameters.
	Exec(id, command string, parameters []string) error

	// Kill stops a running process and uploads its pcap to GCS, or deletes the pcap when no bucket is set.
	Kill(id string) (string, error)

	// Shutdown kills all running processes and handles each pcap as Kill does.
	Shutdown()

	// CleanOrphans removes any leftover /tmp/<uuid>.pcap files from a previous run.
	CleanOrphans()

	// Count returns the number of running processes.
	Count() int
}
