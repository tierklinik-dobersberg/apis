package service

import (
	"github.com/tierklinik-dobersberg/apis/pkg/discovery/wellknown"
)

type cfg struct {
	BaseConfig
	MongoConfig
}

// Example_configure only verifies that Configure compiles with a config
// embedding BaseConfig and MongoConfig. It is not executed.
func Example_configure() {

	instance, _ := Configure(
		wellknown.EventV1ServiceScope,
		cfg{},
	)

	_ = instance
}
