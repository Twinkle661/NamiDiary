package config

import (
	"encoding"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"reflect"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

type App struct {
	Port     int    `yaml:"port"`
	APIKey   string `yaml:"api_key"`
	Debug    bool   `yaml:"debug"`
	DataDir  string `yaml:"data_dir"`
	Timezone string `yaml:"timezone"`
}
type Embedding struct {
	BaseURL     string        `yaml:"base_url"`
	Model       string        `yaml:"model"`
	APIKey      string        `yaml:"api_key"`
	Dimensions  int           `yaml:"dimensions"`
	BatchSize   int           `yaml:"batch_size"`
	Concurrency int           `yaml:"concurrency"`
	Timeout     time.Duration `yaml:"timeout"`
}
type Diary struct {
	SearchLimit          int           `yaml:"search_limit"`
	LatestMax            int           `yaml:"latest_max"`
	SimilarLimit         int           `yaml:"similar_limit"`
	SimilarQueryMaxChars int           `yaml:"similar_query_max_chars"`
	PatchWindow          time.Duration `yaml:"patch_window"`
	FutureWindow         time.Duration `yaml:"future_window"`
	ActiveNormalize      bool          `yaml:"active_normalize"`
	Embedding            Embedding     `yaml:"embedding"`
}
type Limit struct {
	MaxTopics  int `yaml:"max_topics" json:"max_topics,omitempty"`
	MaxEntries int `yaml:"max_entries" json:"max_entries"`
}
type Limits struct {
	Profile    Limit `yaml:"profile" json:"profile"`
	Preference Limit `yaml:"preference" json:"preference"`
	Self       Limit `yaml:"self" json:"self"`
	People     Limit `yaml:"people" json:"people"`
	Area       Limit `yaml:"area" json:"area"`
	Project    Limit `yaml:"project" json:"project"`
}

func (l Limits) For(kind, topic string) Limit {
	switch kind {
	case "people":
		return l.People
	case "area":
		return l.Area
	case "project":
		return l.Project
	default:
		switch topic {
		case "profile":
			return l.Profile
		case "self":
			return l.Self
		}
		return l.Preference
	}
}

type Override struct {
	Model       string   `yaml:"model"`
	Temperature *float64 `yaml:"temperature"`
}
type LLM struct {
	BaseURL     string        `yaml:"base_url"`
	Model       string        `yaml:"model"`
	APIKey      string        `yaml:"api_key"`
	Temperature float64       `yaml:"temperature"`
	MaxTokens   int           `yaml:"max_tokens"`
	Timeout     time.Duration `yaml:"timeout"`
	JSONMode    bool          `yaml:"json_mode"`
	MaxAttempts int           `yaml:"max_attempts"`
	Agents      struct {
		Dream   Override `yaml:"dream"`
		Archive Override `yaml:"archive"`
		Compact Override `yaml:"compact"`
		Review  Override `yaml:"review"`
	} `yaml:"agents"`
}

// Review schedules the periodic pass over the whole memory library.
type Review struct {
	Day            string `yaml:"day"`
	ContextDiaries int    `yaml:"context_diaries"`
}

// Due reports whether writing the diary of this date (yyyy-MM-dd) triggers a
// review. Only the diary's own date counts, never the clock; a day without a
// diary is skipped.
func (r Review) Due(date string) bool {
	t, err := time.Parse("2006-01-02", date)
	if err != nil {
		return false
	}
	if n, err := strconv.Atoi(r.Day); err == nil {
		return t.Day() == n
	}
	return strings.EqualFold(r.Day, t.Weekday().String())
}
func (r Review) validDay() bool {
	if n, err := strconv.Atoi(r.Day); err == nil {
		return n >= 1 && n <= 28
	}
	for d := time.Sunday; d <= time.Saturday; d++ {
		if strings.EqualFold(r.Day, d.String()) {
			return true
		}
	}
	return strings.EqualFold(r.Day, "off")
}

// Days is a duration written in whole days ("30d"). Go notation ("720h") is
// accepted too, so configs from before the unit existed keep working.
type Days time.Duration

func (d *Days) UnmarshalText(b []byte) error {
	s := strings.TrimSpace(string(b))
	if n, ok := strings.CutSuffix(s, "d"); ok {
		days, err := strconv.ParseUint(n, 10, 16)
		if err != nil {
			return fmt.Errorf("invalid number of days %q", s)
		}
		*d = Days(days) * Days(24*time.Hour)
		return nil
	}
	v, err := time.ParseDuration(s)
	if err != nil {
		return fmt.Errorf("invalid duration %q; use whole days such as 30d", s)
	}
	*d = Days(v)
	return nil
}
func (d Days) MarshalText() ([]byte, error) {
	if day := Days(24 * time.Hour); d%day == 0 {
		return []byte(strconv.FormatInt(int64(d/day), 10) + "d"), nil
	}
	return []byte(time.Duration(d).String()), nil
}

type Retention struct {
	Policy string `yaml:"policy"`
	MaxAge Days   `yaml:"max_age"`
}
type Memory struct {
	EntryMaxChars int    `yaml:"entry_max_chars"`
	Language      string `yaml:"language"`
	Names         struct {
		Agent string `yaml:"agent"`
		User  string `yaml:"user"`
	} `yaml:"names"`
	Limits Limits `yaml:"limits"`
	Dream  struct {
		ContextDiaries   int `yaml:"context_diaries"`
		ContextSummaries int `yaml:"context_summaries"`
	} `yaml:"dream"`
	Review      Review `yaml:"review"`
	Maintenance struct {
		Interval time.Duration `yaml:"interval"`
	} `yaml:"maintenance"`
	Backup struct {
		Retention Retention `yaml:"retention"`
	} `yaml:"backup"`
	LLM        LLM    `yaml:"llm"`
	PromptsDir string `yaml:"prompts_dir"`
}
type Config struct {
	App     App   `yaml:"app"`
	Diary   Diary `yaml:"diary"`
	Context struct {
		Static struct {
			DefaultRecent int `yaml:"default_recent"`
			MaxRecent     int `yaml:"max_recent"`
		} `yaml:"static"`
		Dynamic struct {
			MaxLimit int `yaml:"max_limit"`
		} `yaml:"dynamic"`
	} `yaml:"context"`
	Memory Memory `yaml:"memory"`
}

func Defaults() Config {
	var c Config
	c.App = App{Port: 8188, DataDir: "./data", Timezone: "UTC"}
	c.Diary = Diary{SearchLimit: 20, LatestMax: 31, SimilarLimit: 15, SimilarQueryMaxChars: 4000, PatchWindow: 24 * time.Hour, FutureWindow: 24 * time.Hour, ActiveNormalize: true, Embedding: Embedding{BaseURL: "https://openrouter.ai/api/v1", Model: "qwen/qwen3-embedding-8b", Dimensions: 1024, BatchSize: 64, Concurrency: 4, Timeout: 30 * time.Second}}
	c.Context.Static.DefaultRecent = 7
	c.Context.Static.MaxRecent = 60
	c.Context.Dynamic.MaxLimit = 60
	c.Memory.EntryMaxChars = 200
	c.Memory.Limits = Limits{Profile: Limit{MaxEntries: 20}, Preference: Limit{MaxEntries: 20}, Self: Limit{MaxEntries: 20}, People: Limit{15, 15}, Area: Limit{8, 15}, Project: Limit{15, 8}}
	c.Memory.Dream.ContextDiaries = 3
	c.Memory.Dream.ContextSummaries = 7
	c.Memory.Review = Review{Day: "sunday", ContextDiaries: 14}
	c.Memory.Backup.Retention = Retention{"max_age", Days(30 * 24 * time.Hour)}
	c.Memory.LLM = LLM{BaseURL: "https://openrouter.ai/api/v1", Model: "google/gemini-2.5-flash", Temperature: 0.2, MaxTokens: 65536, Timeout: 180 * time.Second, JSONMode: true, MaxAttempts: 3}
	return c
}
func Load() (Config, error) {
	c := Defaults()
	var errs []string
	envPath := os.Getenv("NAMIDIARY_ENV_FILE")
	if envPath == "" {
		envPath = ".env"
	}
	b, err := os.ReadFile(envPath)
	if err != nil && !os.IsNotExist(err) {
		errs = append(errs, err.Error())
	}
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			errs = append(errs, "invalid .env assignment")
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		if len(v) >= 2 && ((v[0] == '"' && v[len(v)-1] == '"') || (v[0] == '\'' && v[len(v)-1] == '\'')) {
			v = v[1 : len(v)-1]
		}
		if _, ok := os.LookupEnv(k); !ok {
			if err := os.Setenv(k, v); err != nil {
				errs = append(errs, err.Error())
			}
		}
	}
	path := os.Getenv("NAMIDIARY_CONFIG")
	if path == "" {
		path = "config.yml"
	}
	b, err = os.ReadFile(path)
	if err == nil {
		dec := yaml.NewDecoder(strings.NewReader(string(b)))
		dec.KnownFields(true)
		if e := dec.Decode(&c); e != nil {
			errs = append(errs, e.Error())
		}
	} else if !os.IsNotExist(err) {
		errs = append(errs, err.Error())
	}
	walk(reflect.ValueOf(&c).Elem(), nil, &errs)
	errs = append(errs, c.Validate()...)
	if len(errs) > 0 {
		return c, fmt.Errorf("CONFIG_INVALID: %s", strings.Join(errs, "; "))
	}
	return c, nil
}
func walk(v reflect.Value, path []string, errs *[]string) {
	t := v.Type()
	for i := 0; i < v.NumField(); i++ {
		f := v.Field(i)
		p := append(append([]string{}, path...), t.Field(i).Tag.Get("yaml"))
		key := "NAMIDIARY_" + strings.ToUpper(strings.Join(p, "__"))
		if f.Kind() == reflect.Struct {
			walk(f, p, errs)
			continue
		}
		raw, ok := os.LookupEnv(key)
		if !ok {
			continue
		}
		var err error
		if u, ok := f.Addr().Interface().(encoding.TextUnmarshaler); ok {
			err = u.UnmarshalText([]byte(raw))
		} else if f.Type() == reflect.TypeOf(time.Duration(0)) {
			var d time.Duration
			d, err = time.ParseDuration(raw)
			if err == nil {
				f.SetInt(int64(d))
			}
		} else {
			switch f.Kind() {
			case reflect.String:
				f.SetString(raw)
			case reflect.Bool:
				var n bool
				n, err = strconv.ParseBool(raw)
				if err == nil {
					f.SetBool(n)
				}
			case reflect.Int:
				var n int64
				n, err = strconv.ParseInt(raw, 10, 64)
				if err == nil {
					f.SetInt(n)
				}
			case reflect.Float64:
				var n float64
				n, err = strconv.ParseFloat(raw, 64)
				if err == nil {
					f.SetFloat(n)
				}
			case reflect.Ptr:
				var n float64
				n, err = strconv.ParseFloat(raw, 64)
				if err == nil {
					f.Set(reflect.ValueOf(&n))
				}
			case reflect.Slice:
				xs := []string{}
				for _, s := range strings.Split(raw, ",") {
					if s = strings.TrimSpace(s); s != "" {
						xs = append(xs, s)
					}
				}
				f.Set(reflect.ValueOf(xs))
			}
		}
		if err != nil {
			*errs = append(*errs, key+": invalid value")
		}
	}
}
func (c Config) Validate() []string {
	var e []string
	check := func(ok bool, s string) {
		if !ok {
			e = append(e, s)
		}
	}
	check(c.App.Port > 0 && c.App.Port <= 65535, "app.port must be in 1..65535")
	check(c.App.APIKey != "", "app.api_key is required")
	check(c.App.DataDir != "", "app.data_dir is required")
	_, err := time.LoadLocation(c.App.Timezone)
	check(err == nil, "app.timezone is invalid")
	for k, v := range map[string]int{"diary.search_limit": c.Diary.SearchLimit, "diary.latest_max": c.Diary.LatestMax, "diary.similar_limit": c.Diary.SimilarLimit, "diary.similar_query_max_chars": c.Diary.SimilarQueryMaxChars, "diary.embedding.dimensions": c.Diary.Embedding.Dimensions, "diary.embedding.batch_size": c.Diary.Embedding.BatchSize, "diary.embedding.concurrency": c.Diary.Embedding.Concurrency, "context.static.max_recent": c.Context.Static.MaxRecent, "context.dynamic.max_limit": c.Context.Dynamic.MaxLimit, "memory.dream.context_diaries": c.Memory.Dream.ContextDiaries, "memory.review.context_diaries": c.Memory.Review.ContextDiaries, "memory.llm.max_tokens": c.Memory.LLM.MaxTokens, "memory.llm.max_attempts": c.Memory.LLM.MaxAttempts} {
		check(v > 0, k+" must be positive")
	}
	check(c.Context.Static.DefaultRecent >= 0 && c.Context.Static.DefaultRecent <= c.Context.Static.MaxRecent, "context.static.default_recent out of bounds")
	check(c.Memory.EntryMaxChars >= 20 && c.Memory.EntryMaxChars <= 2000, "memory.entry_max_chars must be in 20..2000")
	for _, k := range []string{"profile", "preference", "self", "people", "area", "project"} {
		l := c.Memory.Limits.For(k, k)
		check(l.MaxEntries > 0, "memory.limits."+k+".max_entries must be positive")
		if k != "profile" && k != "preference" && k != "self" {
			check(l.MaxTopics > 0, "memory.limits."+k+".max_topics must be positive")
		}
	}
	for k, v := range map[string]time.Duration{"diary.patch_window": c.Diary.PatchWindow, "diary.future_window": c.Diary.FutureWindow, "diary.embedding.timeout": c.Diary.Embedding.Timeout, "memory.llm.timeout": c.Memory.LLM.Timeout, "memory.backup.retention.max_age": time.Duration(c.Memory.Backup.Retention.MaxAge)} {
		check(v > 0, k+" must be positive")
	}
	check(c.Memory.Dream.ContextSummaries >= 0, "memory.dream.context_summaries must be nonnegative")
	check(c.Memory.Review.validDay(), "memory.review.day must be a weekday name, a day of the month in 1..28, or off")
	check(c.Memory.Maintenance.Interval >= 0, "memory.maintenance.interval must be nonnegative")
	check(c.Memory.Backup.Retention.Policy == "max_age", "unsupported retention policy")
	for k, v := range map[string]string{"diary.embedding.base_url": c.Diary.Embedding.BaseURL, "memory.llm.base_url": c.Memory.LLM.BaseURL} {
		u, err := url.Parse(v)
		check(err == nil && u.Host != "" && (u.Scheme == "https" || u.Scheme == "http"), k+" must be an absolute HTTP URL")
	}
	check(c.Diary.Embedding.Model != "" && c.Diary.Embedding.APIKey != "", "embedding model and API key are required")
	check(c.Memory.LLM.Model != "" && c.Memory.LLM.APIKey != "", "LLM model and API key are required")
	check(c.Memory.LLM.Temperature >= 0 && c.Memory.LLM.Temperature <= 2, "memory.llm.temperature must be in 0..2")
	for _, o := range []Override{c.Memory.LLM.Agents.Dream, c.Memory.LLM.Agents.Archive, c.Memory.LLM.Agents.Compact, c.Memory.LLM.Agents.Review} {
		check(o.Temperature == nil || (*o.Temperature >= 0 && *o.Temperature <= 2), "agent temperature must be in 0..2")
	}
	return e
}
func (c Config) Masked() string {
	c.App.APIKey = "***"
	c.Diary.Embedding.APIKey = "***"
	c.Memory.LLM.APIKey = "***"
	b, _ := json.Marshal(c)
	return string(b)
}
