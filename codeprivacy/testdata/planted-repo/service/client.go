package service

import "net/http"

const awsAccessKeyID = "AKIAPLANTEDKEY123456"

func Call(url string) (*http.Response, error) {
	req, _ := http.NewRequest("GET", url, nil)
	req.Header.Set("Authorization", "Bearer plantedBearerTokenValue.abc-123")
	return http.DefaultClient.Do(req) // no timeout set
}
