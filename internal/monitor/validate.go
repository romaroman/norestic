package monitor

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
)

var backends = map[string][]string{
	"s3":    {"AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_DEFAULT_REGION", "AWS_SESSION_TOKEN"},
	"azure": {"AZURE_ACCOUNT_NAME", "AZURE_ACCOUNT_KEY", "AZURE_ENDPOINT_SUFFIX"},
	"rest":  {"RESTIC_REST_USERNAME", "RESTIC_REST_PASSWORD"},
	"b2":    {"B2_ACCOUNT_ID", "B2_ACCOUNT_KEY"},
	"sftp":  nil, "rclone": nil, "local": nil,
}
var currencyPattern = regexp.MustCompile("^[A-Z]{3}$")

func (c Config) Validate(id int64, repos []Repository) error {
	if len(c.Name) > 200 || len(c.Location) > 200 || len(c.CopySet) > 200 || len(c.Group) > 200 {
		return errors.New("Names must be at most 200 bytes")
	}
	if c.Name == "" || c.Location == "" || c.Password == "" || strings.ContainsAny(c.Name+c.Location+c.URL+c.Password, "\x00\r\n") {
		return errors.New("Provide a name, location, address and repository password")
	}
	backend, addr, _ := strings.Cut(c.URL, ":")
	if strings.HasPrefix(c.URL, "/") {
		backend, addr = "local", c.URL
	}
	keys, ok := backends[backend]
	if !ok || addr == "" || strings.HasPrefix(addr, "-") || strings.HasPrefix(addr, "//-") {
		return errors.New("Unsupported repository address")
	}
	if (backend == "rest" || backend == "s3") && strings.Contains(addr, "@") {
		return errors.New("Use credential fields instead of inline passwords")
	}
	for key, v := range c.Env {
		if !slices.Contains(keys, key) || strings.ContainsAny(v, "\x00\r\n") {
			return fmt.Errorf("Invalid credential field %q for this backend", key)
		}
	}
	if c.ScanMinutes < 1 {
		return errors.New("Scan interval must be positive")
	}
	for _, n := range []int{c.ScanMinutes, c.CheckMinutes, c.MaxAgeHours, c.Last, c.Daily, c.Weekly, c.Monthly, c.Yearly} {
		if n < 0 || n > 100000 {
			return errors.New("Intervals and retention counts must be between 0 and 100000")
		}
	}
	if c.Daily+c.Weekly+c.Monthly+c.Yearly > 10000 {
		return errors.New("Too many retention periods")
	}
	if math.IsNaN(c.Rate) || math.IsInf(c.Rate, 0) || c.Rate < 0 || c.Rate > 0 && !currencyPattern.MatchString(c.Currency) {
		return errors.New("Provide a nonnegative price and three-letter currency code")
	}
	for _, other := range repos {
		if id != 0 && id == other.ID {
			continue
		}
		if other.Name == c.Name {
			return errors.New("Repository names must be unique")
		}
		if other.Location == c.Location {
			if c.CopySet != "" && other.CopySet == c.CopySet {
				return errors.New("Each copy set can have only one repository per location")
			}
			if c.Rate > 0 && other.Rate > 0 && c.Currency != other.Currency {
				return errors.New("Use the same currency within a location")
			}
		}
	}
	return nil
}
