package store

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

// This file implements versioned secrets: per-secret rotation settings,
// per-version UUIDs, a usage ticker, and the rotation lifecycle. Everything is
// stored in the reserved companion records that live next to the secret itself
// (see the __setting__/__metadata__/__old_values__ prefixes in secret.go), so
// a secret and its whole version history share one fate.

// Reserved companion name prefixes. A secret named "db_password" carries its
// system-managed state in three sibling records whose names start with these
// prefixes; those siblings are never listed or manageable through the normal
// secret API.
const (
	SettingPrefix  = "__setting__"
	MetadataPrefix = "__metadata__"
	// OldValuesPrefix ("__old_values__") is declared in secret.go.
)

// SettingName returns the companion name that holds the rotation/generation
// settings of the secret named key.
func SettingName(key string) string { return SettingPrefix + key }

// MetadataName returns the companion name that holds the version metadata of
// the secret named key.
func MetadataName(key string) string { return MetadataPrefix + key }

// ErrNoRotationSetting reports that a secret has no __setting__ companion, so
// it is manually managed and can neither be rotated automatically nor
// versioned.
var ErrNoRotationSetting = errors.New("secret has no rotation setting")

// VersionStatus values recorded for each entry of SecretMetadata.Versions.
const (
	VersionCurrent  = "current"
	VersionPrevious = "previous"
)

// Tick outcome statuses returned by Store.Tick.
const (
	TickCurrent  = "current"  // the version is the current one
	TickPrevious = "previous" // a newer version exists; re-fetch
	TickRetired  = "retired"  // the version was evicted; re-fetch
)

// Rotate outcome statuses returned by Store.RotateSecret.
const (
	RotateApplied  = "rotated"  // a new value was generated/stored
	RotateDeferred = "deferred" // rotation postponed because a version is in use
)

// Duration is a time.Duration that unmarshals from a JSON string such as
// "30d", "7d", "24h" or "1d12h", or from a bare number of days (30). It is
// used for the rotation settings so authors can write human durations in the
// companion document.
type Duration time.Duration

// AsDuration returns the underlying time.Duration.
func (d Duration) AsDuration() time.Duration { return time.Duration(d) }

// Days returns the duration expressed in whole days.
func (d Duration) Days() int64 {
	return int64(time.Duration(d) / (24 * time.Hour))
}

// UnmarshalJSON parses a duration from a string or a number of days.
func (d *Duration) UnmarshalJSON(b []byte) error {
	s := string(b)
	if s == "null" || strings.TrimSpace(s) == "" || s == `""` {
		*d = 0
		return nil
	}
	var n int64
	if err := json.Unmarshal(b, &n); err == nil {
		*d = Duration(n * int64(24*time.Hour))
		return nil
	}
	var str string
	if err := json.Unmarshal(b, &str); err != nil {
		return err
	}
	parsed, err := parseSpecDuration(str)
	if err != nil {
		return err
	}
	*d = Duration(parsed)
	return nil
}

// MarshalJSON renders the duration as a human string.
func (d Duration) MarshalJSON() ([]byte, error) {
	return json.Marshal(specDurationString(time.Duration(d)))
}

// durationRe matches a number followed by an optional unit token.
var durationRe = regexp.MustCompile(`(\d+(?:\.\d+)?)\s*([a-zA-Zµ]*)`)

// parseSpecDuration parses durations with day support, on top of Go's built-in
// units. A bare number is treated as days; "d" means days.
func parseSpecDuration(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, nil
	}
	if n, err := strconv.ParseFloat(s, 64); err == nil {
		return time.Duration(n * float64(24*time.Hour)), nil
	}
	toks := durationRe.FindAllStringSubmatch(s, -1)
	if len(toks) == 0 {
		return 0, fmt.Errorf("invalid duration %q", s)
	}
	var total time.Duration
	for _, t := range toks {
		n, err := strconv.ParseFloat(t[1], 64)
		if err != nil {
			return 0, fmt.Errorf("invalid duration %q", s)
		}
		unit := strings.ToLower(t[2])
		var per time.Duration
		switch unit {
		case "", "d", "day", "days":
			per = 24 * time.Hour
		case "h", "hr", "hrs", "hour", "hours":
			per = time.Hour
		case "m", "min", "mins", "minute", "minutes":
			per = time.Minute
		case "s", "sec", "secs", "second", "seconds":
			per = time.Second
		case "ms", "millisecond", "milliseconds":
			per = time.Millisecond
		case "us", "µs", "microsecond", "microseconds":
			per = time.Microsecond
		case "ns", "nanosecond", "nanoseconds":
			per = time.Nanosecond
		default:
			return 0, fmt.Errorf("invalid duration unit %q in %q", t[2], s)
		}
		total += time.Duration(n * float64(per))
	}
	return total, nil
}

// specDurationString renders a duration the way it would be authored in a
// setting: days first, then the Go representation of the remainder.
func specDurationString(d time.Duration) string {
	if d == 0 {
		return "0d"
	}
	days := int64(d / (24 * time.Hour))
	rem := d - time.Duration(days)*24*time.Hour
	if days <= 0 {
		return d.String()
	}
	if rem == 0 {
		return strconv.FormatInt(days, 10) + "d"
	}
	return strconv.FormatInt(days, 10) + "d" + rem.String()
}

// Generator selects a value generator and its parameters. For a login+password
// secret the Generator itself is empty and Login/Password hold the generators
// for each half.
type Generator struct {
	// Kind is random | uuid | hex | base64 | passphrase.
	Kind string `json:"kind"`
	// Length is the requested length (random/hex/base64) in bytes or runes.
	Length int `json:"length,omitempty"`
	// Charset names the character set for random values: alnum (default),
	// upper, lower, digits, hex, special, all, or a literal set.
	Charset string `json:"charset,omitempty"`
	// Words is the number of words for a passphrase.
	Words int `json:"words,omitempty"`
	// Login and Password hold the per-half generators for login+password
	// secrets.
	Login    *Generator `json:"login,omitempty"`
	Password *Generator `json:"password,omitempty"`
}

// Setting controls generation and rotation for one secret. It is stored in the
// secret's __setting__ companion.
type Setting struct {
	// Type is secret or login+password.
	Type string `json:"type"`
	// Generator selects how values are produced.
	Generator Generator `json:"generator"`
	// Rotation holds the rotation policy.
	Rotation RotationPolicy `json:"rotation"`
}

// RotationPolicy is the rotation section of a Setting.
type RotationPolicy struct {
	// Period is the interval between automatic rotations. When zero the
	// secret is never rotated on a schedule (only by admin action).
	Period Duration `json:"period,omitempty"`
	// Coexisting is how many values stay valid at once: the current one plus
	// Coexisting-1 previous. Bounds __old_values__. Default 1, minimum 1.
	Coexisting int `json:"coexisting,omitempty"`
	// DeferIfActive postpones a rotation (and alerts) when it would evict a
	// version ticked within the last hour. Default true.
	DeferIfActive *bool `json:"defer_if_active,omitempty"`
	// MaxDefer bounds how long a rotation may be deferred. After it elapses
	// the rotation proceeds anyway and is reported as forced. Zero means
	// never force. Default 7d.
	MaxDefer Duration `json:"max_defer,omitempty"`
	// Silence is how long this versioned secret may go without a read or
	// tick before the rotation pass raises a secret.silent alert. Zero
	// (the default) disables the silence alert for this secret.
	Silence Duration `json:"silence,omitempty"`
}

// Generate renders a new value for the setting: a bare value for a secret
// type, or a {"login":...,"password":...} object for login+password.
func (s Setting) Generate() (string, error) { return s.generate() }

// Validate checks the setting for typos before it is stored: the type must be
// secret or login+password and every generator kind must be known.
func (s Setting) Validate() error {
	switch strings.ToLower(s.Type) {
	case "secret":
		return validateSingle(&s.Generator)
	case "login+password":
		if s.Generator.Login != nil {
			if err := validateSingle(s.Generator.Login); err != nil {
				return err
			}
		}
		if s.Generator.Password != nil {
			if err := validateSingle(s.Generator.Password); err != nil {
				return err
			}
		}
		return nil
	default:
		return fmt.Errorf("setting type must be \"secret\" or \"login+password\", got %q", s.Type)
	}
}

func validateSingle(g *Generator) error {
	switch strings.ToLower(g.Kind) {
	case "", "random", "uuid", "hex", "base64", "passphrase":
		return nil
	default:
		return fmt.Errorf("unknown generator kind %q", g.Kind)
	}
}

// CoexistingCount returns the effective number of coexisting values, applying
// the default of one and a floor of one.
func (p RotationPolicy) CoexistingCount() int {
	if p.Coexisting <= 0 {
		return 1
	}
	return p.Coexisting
}

// DeferActive reports whether deferral is requested.
func (p RotationPolicy) DeferActive() bool {
	return p.DeferIfActive == nil || *p.DeferIfActive
}

// MaxDeferDuration returns the effective max-defer interval.
func (p RotationPolicy) MaxDeferDuration() time.Duration {
	return p.MaxDefer.AsDuration()
}

// applyDefaults fills in the documented defaults for an unset policy.
func (p *RotationPolicy) applyDefaults() {
	if p.Coexisting <= 0 {
		p.Coexisting = 1
	}
}

// SecretVersion is one entry of the metadata versions list, newest first.
type SecretVersion struct {
	// UUID is the opaque v4 identity of this value; it is never derived from
	// the value itself.
	UUID string `json:"uuid"`
	// Created is when this value was set.
	Created time.Time `json:"created"`
	// Status is current or previous.
	Status string `json:"status"`
	// LastUsed is the latest tick across all clients.
	LastUsed time.Time `json:"last_used,omitempty"`
	// Clients maps a client identity to its last tick time.
	Clients map[string]time.Time `json:"clients,omitempty"`
}

// SecretMetadata is the document stored in a secret's __metadata__ companion.
type SecretMetadata struct {
	// Created is when the secret was first stored.
	Created time.Time `json:"created"`
	// Updated is when the current value was last set.
	Updated time.Time `json:"updated"`
	// LastRead is the last time the current value was read server-side.
	LastRead time.Time `json:"last_read,omitempty"`
	// NextRotation is the scheduled next rotation, if any.
	NextRotation *time.Time `json:"next_rotation,omitempty"`
	// Current is the UUID of the current version.
	Current string `json:"current"`
	// DeferredSince is when the current rotation first became due and was
	// deferred; it bounds max_defer.
	DeferredSince *time.Time `json:"deferred_since,omitempty"`
	// Versions lists every valid version, newest first.
	Versions []SecretVersion `json:"versions"`
}

// OldValue is one entry of a secret's __old_values__ history: a previous value
// together with the UUID of the version it belonged to.
type OldValue struct {
	UUID  string `json:"uuid"`
	Value string `json:"value"`
}

// SecretVersionIndex is a derived, store-managed index mapping a version UUID
// to the secret it belongs to. It exists only so the ticker endpoint can
// resolve a UUID to its secret. The source of truth for a version's live
// state is the secret's __metadata__ companion; the index merely locates it.
type SecretVersionIndex struct {
	ID        uint64 `gorm:"primaryKey"`
	UUID      string `gorm:"size:36;not null;uniqueIndex"`
	ProjectID uint64 `gorm:"not null;index"`
	Name      string `gorm:"size:255;not null"`
	CreatedAt time.Time
}

// TableName pins the table name for the version index.
func (SecretVersionIndex) TableName() string { return "secret_version_index" }

// TickResult is the outcome of one ticker call.
type TickResult struct {
	// Status is current, previous or retired.
	Status string
	// Current is the UUID of the secret's current version.
	Current string
	// Stale reports that a previous version is still being used; the rotation
	// pass reports it as a version.stale event.
	Stale bool
}

// RotateResult is the outcome of one rotation attempt.
type RotateResult struct {
	// Status is rotated or deferred.
	Status string
	// Forced reports whether a deferred rotation was forced past max_defer.
	Forced bool
	// Value is the new value (set when Status is rotated).
	Value string
	// UUID is the UUID of the new current version (set when rotated).
	UUID string
	// Evicted is the UUID of a version that left the valid set ("" if none).
	Evicted string
	// Deferred is how long the rotation has now been deferred.
	Deferred time.Duration
}

// RotateOptions tunes one Store.RotateSecret call.
type RotateOptions struct {
	// Value, when non-empty, is used as the new value instead of generating
	// one (manual rotation / admin PUT).
	Value string
	// SkipDefer bypasses the defer check entirely (admin actions force the
	// new value regardless of in-use versions).
	SkipDefer bool
}

// --- generators -----------------------------------------------------------

var charsetAlnum = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
var charsetLower = "abcdefghijklmnopqrstuvwxyz"
var charsetUpper = "ABCDEFGHIJKLMNOPQRSTUVWXYZ"
var charsetDigits = "0123456789"
var charsetHex = "0123456789abcdef"
var charsetSpecial = "!@#$%^&*()-_=+[]{}"

// charsetFor resolves a charset name to its concrete rune set; an unknown
// non-empty name is used literally.
func charsetFor(name string) string {
	switch strings.ToLower(name) {
	case "", "alnum":
		return charsetAlnum
	case "lower":
		return charsetLower
	case "upper":
		return charsetUpper
	case "digits":
		return charsetDigits
	case "hex":
		return charsetHex
	case "special":
		return charsetSpecial
	case "all":
		return charsetAlnum + charsetSpecial
	default:
		if name != "" {
			return name
		}
		return charsetAlnum
	}
}

func randomIndex(max int) (int, error) {
	if max <= 0 {
		return 0, nil
	}
	n, err := rand.Int(rand.Reader, big.NewInt(int64(max)))
	if err != nil {
		return 0, err
	}
	return int(n.Int64()), nil
}

func randomString(g Generator) (string, error) {
	n := g.Length
	if n <= 0 {
		n = 32
	}
	cs := charsetFor(g.Charset)
	buf := make([]byte, n)
	for i := range buf {
		idx, err := randomIndex(len(cs))
		if err != nil {
			return "", err
		}
		buf[i] = cs[idx]
	}
	return string(buf), nil
}

func hexValue(g Generator) (string, error) {
	n := g.Length
	if n <= 0 {
		n = 32
	}
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func base64Value(g Generator) (string, error) {
	n := g.Length
	if n <= 0 {
		n = 32
	}
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(buf), nil
}

func passphraseValue(g Generator) (string, error) {
	words := g.Words
	if words <= 0 {
		words = 5
	}
	out := make([]string, words)
	for i := range out {
		idx, err := randomIndex(len(passphraseWords))
		if err != nil {
			return "", err
		}
		out[i] = passphraseWords[idx]
	}
	return strings.Join(out, "-"), nil
}

// generateSingle renders one value from a single generator.
func generateSingle(g Generator) (string, error) {
	switch strings.ToLower(g.Kind) {
	case "", "random":
		return randomString(g)
	case "uuid":
		return uuid.NewString(), nil
	case "hex":
		return hexValue(g)
	case "base64":
		return base64Value(g)
	case "passphrase":
		return passphraseValue(g)
	default:
		return "", fmt.Errorf("unknown generator kind %q", g.Kind)
	}
}

// generate renders the value document for a setting: a bare value for a secret
// type, or a {"login":...,"password":...} object for login+password.
func (s Setting) generate() (string, error) {
	if strings.EqualFold(s.Type, "login+password") {
		loginGen := s.Generator.Login
		if loginGen == nil {
			g := Generator{Kind: "random", Length: 16, Charset: "alnum"}
			loginGen = &g
		}
		passGen := s.Generator.Password
		if passGen == nil {
			g := Generator{Kind: "random", Length: 32, Charset: "all"}
			passGen = &g
		}
		login, err := generateSingle(*loginGen)
		if err != nil {
			return "", err
		}
		password, err := generateSingle(*passGen)
		if err != nil {
			return "", err
		}
		obj, err := json.Marshal(map[string]string{"login": login, "password": password})
		if err != nil {
			return "", err
		}
		return string(obj), nil
	}
	return generateSingle(s.Generator)
}

// passphraseWords is the word pool for passphrase generation.
var passphraseWords = []string{
	"able", "acorn", "affirm", "agile", "align", "aloud", "amber", "anchor",
	"ankle", "apex", "arcade", "argon", "aspen", "atlas", "autumn", "avalanche",
	"badge", "bamboo", "banner", "barber", "basil", "bazaar", "beacon", "beaver",
	"berry", "biscuit", "blossom", "bobbin", "bonbon", "breeze", "brisk", "brocade",
	"bubble", "buckle", "buffalo", "bugle", "bunny", "butter", "cactus", "candle",
	"canyon", "caramel", "carpet", "caterer", "cedar", "celery", "cement", "cereal",
	"chaff", "chariot", "cheese", "cherish", "chisel", "citrus", "clarify", "claw",
	"cliff", "clover", "cobalt", "cocoa", "coconut", "coffee", "compass", "copper",
	"coral", "corridor", "cousin", "cradle", "crisp", "crystal", "cucumber", "curtain",
	"daisy", "dancer", "dapple", "dawn", "debris", "decree", "defrost", "delight",
	"desert", "diesel", "dimple", "dinghy", "dolphin", "donut", "dormant", "dovetail",
	"dragon", "drift", "dust", "dynamite", "eagle", "ebony", "ecru", "eddy",
	"elder", "elm", "ember", "emerald", "engine", "equinox", "erica", "escort",
	"estate", "evoke", "fabric", "falcon", "fanny", "fathom", "feather", "fern",
	"festival", "fiber", "figment", "fifty", "finale", "fjord", "flame", "flask",
	"flavor", "flicker", "flint", "flora", "flourish", "fossil", "fountain", "freckle",
	"frog", "frontier", "frost", "fuchsia", "gadget", "galaxy", "gambit", "garden",
	"garlic", "gecko", "gemstone", "genuine", "gesture", "ginger", "glossy", "goblet",
	"golf", "gondola", "gorge", "gossip", "grape", "granite", "gravity", "grove",
	"gyro", "haddock", "hail", "halyard", "hamlet", "harbor", "harvest", "hatch",
	"haven", "hazard", "hazel", "herring", "hide", "hinge", "hollow", "homemade",
	"honey", "horizon", "husk", "hybrid", "icon", "idol", "iguana", "imbue",
	"indent", "index", "infuse", "ingot", "inkling", "input", "insect", "insignia",
	"intense", "iris", "iron", "ivory", "jacket", "jaguar", "jazz", "jelly",
	"jewel", "jigsaw", "jolt", "journey", "jumble", "juniper", "kale", "karate",
	"ketchup", "kiosk", "kite", "knack", "knight", "knob", "knot", "koala",
	"lagoon", "lance", "lantern", "lard", "lasso", "lavender", "ledger", "lemon",
	"lender", "leopard", "level", "lever", "lily", "linen", "lion", "lizard",
	"lobby", "locker", "locust", "lollipop", "lotus", "luggage", "lullaby", "lumber",
	"lunar", "luggage", "luster", "luxe", "magnet", "magic", "mango", "marble",
	"marlin", "maroon", "masque", "matte", "meadow", "medal", "melon", "mimic",
	"mineral", "mint", "mirror", "mocha", "molten", "monarch", "mosaic", "muffin",
	"mulberry", "museum", "mural", "musical", "nectar", "needle", "nectar", "noble",
	"nomad", "nook", "normal", "novel", "oak", "ocean", "ogre", "oasis",
	"oboe", "ocean", "olive", "onyx", "opaque", "orchid", "organ", "otter",
	"overture", "owl", "oxygen", "oyster", "paddle", "palette", "pancake", "panther",
	"papaya", "parrot", "pastel", "pasta", "peach", "pebble", "pedal", "pencil",
	"pepper", "perch", "perfume", "pesto", "petal", "pewter", "phoenix", "piano",
	"picnic", "pigeon", "pillar", "pilot", "pinch", "pint", "piston", "plaza",
	"plush", "plunge", "poem", "poison", "polka", "pomelo", "poodle", "porch",
	"portico", "pose", "potion", "powder", "prairie", "prism", "prose", "pulse",
	"puppy", "pyramid", "quartz", "quiver", "rabbit", "racoon", "radar", "rainbow",
	"ranch", "raptor", "raven", "riddle", "ridge", "ripple", "rival", "river",
	"robin", "rocket", "rotary", "ruby", "ruffle", "saddle", "saga", "salmon",
	"sand", "sawtooth", "scandal", "scissor", "sculpt", "seafood", "sedan", "sentry",
	"sepia", "sequoia", "sermon", "settle", "shadow", "shampoo", "shatter", "shuttle",
	"sieve", "silk", "silvery", "singer", "sip", "skillet", "sleigh", "slalom",
	"sleeve", "slim", "sliver", "slug", "smile", "smoke", "snack", "snore",
	"snout", "soar", "socket", "solar", "somber", "sonnet", "sparrow", "spear",
	"spice", "spider", "spindle", "spoon", "spray", "sprint", "sponge", "spree",
	"spree", "squad", "square", "squash", "stable", "stadium", "stair", "stallion",
	"steam", "stereo", "stitch", "stole", "stone", "stork", "strawberry", "stream",
	"string", "strut", "stud", "sturdy", "stylish", "subtle", "sugar", "suit",
	"summit", "sunny", "sunny", "sunset", "sushi", "swan", "swatch", "swim",
	"swirl", "syrup", "tackle", "tadpole", "tag", "talent", "tangle", "tap",
	"tarpon", "teal", "temple", "tennis", "tessera", "thicket", "thorn", "thrill",
	"throb", "tidbit", "tiger", "tile", "tinder", "tinsel", "titan", "toad",
	"toast", "tobacco", "toe", "token", "toll", "tomato", "tonic", "topaz",
	"tornado", "totem", "towel", "toy", "trader", "trail", "trait", "tram",
	"trance", "trapeze", "tray", "treasure", "tree", "trend", "trio", "trout",
	"truly", "tub", "tundra", "tulip", "tunnel", "turret", "turtle", "twig",
	"twist", "tycoon", "tyre", "ultra", "umbrella", "unicorn", "uniform", "union",
	"unique", "unity", "update", "urban", "urchin", "utility", "utmost", "vacuum",
	"valley", "valve", "vanilla", "vapour", "velvet", "venture", "verdict", "vessel",
	"vest", "veteran", "vigor", "villa", "vinegar", "violin", "vision", "vivid",
	"vixen", "voyage", "wagon", "waffle", "walnut", "wander", "warble", "wasabi",
	"watch", "water", "watt", "wave", "weasel", "weave", "whale", "whisker",
	"whistle", "wild", "willow", "winder", "window", "witness", "wolf", "wool",
	"word", "workout", "wren", "wrist", "yacht", "yam", "yarn", "year",
	"yodel", "yonder", "young", "youth", "zeal", "zebra", "zenith", "zipper",
	"zither", "zombie", "zone", "zoo", "zoom",
}
