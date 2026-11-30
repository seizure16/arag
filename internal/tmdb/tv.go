package tmdb

import (
	"context"
	"encoding/json"
	"net/url"
	"strconv"
	"strings"
)

// SearchTV searches television series using their first air year.
func (c *Client) SearchTV(ctx context.Context, query, year string) ([]Movie, error) {
	if !c.Configured() {
		return nil, errRequest
	}
	values := url.Values{"query": {strings.TrimSpace(query)}, "language": {"en-US"}, "include_adult": {"false"}}
	if year != "" {
		values.Set("first_air_date_year", year)
	}
	body, _, err := c.get(ctx, c.baseURL+"/search/tv?"+values.Encode(), true, jsonLimit)
	if err != nil {
		return nil, err
	}
	var response struct {
		Results []json.RawMessage `json:"results"`
	}
	if json.Unmarshal(body, &response) != nil {
		return nil, errRequest
	}
	results := []Movie{}
	for _, raw := range response.Results {
		m, err := decodeTV(raw)
		if err == nil && m.ID > 0 && m.Title != "" {
			results = append(results, m)
		}
		if len(results) == 20 {
			break
		}
	}
	return results, nil
}

// TVDetails retrieves series details in the shared browser metadata format.
func (c *Client) TVDetails(ctx context.Context, id int) (Movie, error) {
	if !c.Configured() || id <= 0 {
		return Movie{}, errRequest
	}
	body, _, err := c.get(ctx, c.baseURL+"/tv/"+strconv.Itoa(id)+"?language=en-US&append_to_response=credits", true, jsonLimit)
	if err != nil {
		return Movie{}, err
	}
	m, err := decodeTV(body)
	if err != nil || m.ID != id || m.Title == "" {
		return Movie{}, errRequest
	}
	return m, nil
}
func decodeTV(body []byte) (Movie, error) {
	var fields map[string]json.RawMessage
	if json.Unmarshal(body, &fields) != nil {
		return Movie{}, errRequest
	}
	fields["title"] = fields["name"]
	fields["release_date"] = fields["first_air_date"]
	if raw, ok := fields["episode_run_time"]; ok {
		var runtimes []int
		if json.Unmarshal(raw, &runtimes) == nil && len(runtimes) > 0 {
			fields["runtime"], _ = json.Marshal(runtimes[0])
		}
	}
	normalized, err := json.Marshal(fields)
	if err != nil {
		return Movie{}, errRequest
	}
	var details wireDetails
	if json.Unmarshal(normalized, &details) != nil {
		return Movie{}, errRequest
	}
	return details.movie(), nil
}
