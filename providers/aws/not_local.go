package aws

import "slices"

// NotInLocalAWS reports whether the local AWS (Floci 2.2.0) does not have a service at all: it answered "Unknown operation" to
// every call that was tried on 2026-12-26. It says nothing about a service that is not here.
func NotInLocalAWS(serviceID string) bool {
	return slices.Contains([]string{"aws_service:iot-greengrass", "aws_service:location-service"}, serviceID)
}
