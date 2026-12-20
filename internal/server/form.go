package server

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/romaroman/norestic/internal/monitor"
)

func configure(req *http.Request, r *monitor.Repository, repos []monitor.Repository) error {
	value := func(k string) string { return strings.TrimSpace(req.PostForm.Get(k)) }
	c := monitor.Config{
		Name: value("name"), Location: value("location"), CopySet: value("copy"),
		Group: value("group"), Comment: value("comment"), Enabled: value("enabled") == "on",
		URL: value("url"), Password: req.PostForm.Get("password"), Currency: strings.ToUpper(value("currency")),
	}
	if c.Location == "" {
		c.Location = "Default"
	}
	for key, p := range map[string]*int{
		"scan": &c.ScanMinutes, "check": &c.CheckMinutes, "age": &c.MaxAgeHours,
		"daily": &c.Daily, "weekly": &c.Weekly, "monthly": &c.Monthly, "yearly": &c.Yearly, "last": &c.Last,
	} {
		if value(key) == "" {
			continue
		}
		n, err := strconv.Atoi(value(key))
		if err != nil {
			return fmt.Errorf("Invalid %s", key)
		}
		*p = n
	}
	if value("rate") != "" {
		n, err := strconv.ParseFloat(value("rate"), 64)
		if err != nil {
			return errors.New("Invalid rate")
		}
		c.Rate = n
	}
	if c.URL == r.URL {
		if c.Password == "" {
			c.Password = r.Password
		}
		c.Env = r.Env
	} else if r.ID != 0 {
		return errors.New("Add a new monitor for another address to keep separate history")
	}
	if credentials := value("credentials"); credentials != "" {
		c.Env = map[string]string{}
		for _, line := range strings.Split(credentials, "\n") {
			k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
			if !ok {
				return errors.New("Enter credentials as KEY=value, one per line")
			}
			c.Env[k] = v
		}
	} else if value("clear") == "on" {
		c.Env = nil
	}
	if err := c.Validate(r.ID, repos); err != nil {
		return err
	}
	r.Config = c
	if len(r.History) > 0 {
		r.Warnings = c.RetentionWarnings(r.Snapshots, time.Now())
	}
	return nil
}
