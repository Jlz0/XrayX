package panel

import "github.com/Jlz0/XrayX/service/controller"

func getDefaultLogConfig() *LogConfig {
	return &LogConfig{
		Level:      "none",
		AccessPath: "",
		ErrorPath:  "",
		Format:     "text",
	}
}

func getDefaultConnectionConfig() *ConnectionConfig {
	return &ConnectionConfig{
		Handshake:    4,
		ConnIdle:     30,
		UplinkOnly:   2,
		DownlinkOnly: 4,
		BufferSize:   64,
	}
}

func getDefaultControllerConfig() controller.Config {
	return controller.Config{
		ListenIP:       "0.0.0.0",
		SendIP:         "0.0.0.0",
		UpdatePeriodic: 60,
		DNSType:        "AsIs",
	}
}

// getDefaultRetryConfig is the XrayX-only retry policy for unreachable panels.
func getDefaultRetryConfig() *RetryConfig {
	return &RetryConfig{
		InitialInterval: 5,
		MaxInterval:     300,
	}
}
