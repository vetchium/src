// Package shardkeys holds the encryption keys of a portal's country_shards
// (country-shards.md CS-KEY).
package shardkeys

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"sync"

	"github.com/jackc/pgx/v5"
	directoryspec "github.com/vetchium/src/typespec/directory"

	"backend/internal/credentials"
	"backend/internal/db/sqlc"
	"backend/internal/shardtx"
)

// Portal is whose secrets a key protects.
type Portal string

const (
	Hub  Portal = "hub"
	Orgs Portal = "orgs"
)

// Source answers the key of one use of the rows of one number. Number 0 is the
// rows of no account, which keep the tenant's key (CS-KEY-002).
type Source interface {
	// Subkey is for a new value: it creates the number's key when this tenant
	// holds the number and has none.
	Subkey(
		ctx context.Context, number int32, purpose string,
	) ([32]byte, error)
	// StoredSubkey is for a stored value, with the number of its row. It never
	// creates a key.
	StoredSubkey(
		ctx context.Context, number int32, purpose string,
	) ([32]byte, error)
}

// Database is the tenant pool.
type Database interface {
	sqlc.DBTX
	shardtx.Beginner
}

// Holder lists the country_shards of this tenant.
type Holder interface {
	Held() []directoryspec.CountryShard
}

type Config struct {
	Database Database
	Portal   Portal
	// TenantSubkey derives from the portal's root key of this tenant, which
	// also seals the key of each number.
	TenantSubkey func(purpose string) [32]byte
	Shards       Holder
	TenantID     string
	Process      string
	Log          *slog.Logger
}

// Keyring is the Source of one portal in one tenant. It is safe for concurrent
// use. A number's key never changes, so a loaded key stays.
type Keyring struct {
	config  Config
	queries *sqlc.Queries

	mu   sync.RWMutex
	keys map[int32][32]byte
}

func New(config Config) *Keyring {
	return &Keyring{
		config: config, queries: sqlc.New(config.Database),
		keys: map[int32][32]byte{},
	}
}

var errNoKey = errors.New("the country_shard has no key")

// Ensure loads the key of every held number, and creates the missing ones. A
// number that fails does not stop the others.
func (k *Keyring) Ensure(ctx context.Context) {
	for _, shard := range k.config.Shards.Held() {
		number := int32(shard.CountryShardID)
		if _, err := k.key(ctx, number, true); err != nil &&
			!errors.Is(err, context.Canceled) {
			k.config.Log.Error("country_shard key not loaded",
				"portal", k.config.Portal, "country_shard_id", number,
				"error", err)
		}
	}
}

func (k *Keyring) Subkey(
	ctx context.Context, number int32, purpose string,
) ([32]byte, error) {
	return k.subkey(ctx, number, purpose, true)
}

func (k *Keyring) StoredSubkey(
	ctx context.Context, number int32, purpose string,
) ([32]byte, error) {
	return k.subkey(ctx, number, purpose, false)
}

func (k *Keyring) subkey(
	ctx context.Context, number int32, purpose string, create bool,
) ([32]byte, error) {
	if number == 0 {
		return k.config.TenantSubkey(purpose), nil
	}
	key, err := k.key(ctx, number, create)
	if err != nil {
		return [32]byte{}, fmt.Errorf(
			"%s key of country_shard %d: %w", k.config.Portal, number, err,
		)
	}
	return credentials.DeriveSubkey(
		"vetchium-"+string(k.config.Portal)+"-shard-subkey", key, purpose,
	), nil
}

func (k *Keyring) key(
	ctx context.Context, number int32, create bool,
) ([32]byte, error) {
	k.mu.RLock()
	key, known := k.keys[number]
	k.mu.RUnlock()
	if known {
		return key, nil
	}
	key, err := k.load(ctx, number)
	if errors.Is(err, errNoKey) && create {
		if err := k.create(ctx, number); err != nil {
			return [32]byte{}, err
		}
		key, err = k.load(ctx, number)
	}
	if err != nil {
		return [32]byte{}, err
	}
	k.mu.Lock()
	k.keys[number] = key
	k.mu.Unlock()
	return key, nil
}

func (k *Keyring) load(ctx context.Context, number int32) ([32]byte, error) {
	sealed, err := k.queries.GetCountryShardKey(ctx,
		sqlc.GetCountryShardKeyParams{
			Portal: string(k.config.Portal), CountryShardID: number,
		})
	if errors.Is(err, pgx.ErrNoRows) {
		return [32]byte{}, errNoKey
	}
	if err != nil {
		return [32]byte{}, fmt.Errorf("get country_shard key: %w", err)
	}
	return Open(k.wrappingKey(), k.config.Portal, number, sealed)
}

func (k *Keyring) create(ctx context.Context, number int32) error {
	if !k.holds(number) {
		return fmt.Errorf("this tenant does not hold the number: %w", errNoKey)
	}
	var key [32]byte
	if _, err := rand.Read(key[:]); err != nil {
		return fmt.Errorf("generate country_shard key: %w", err)
	}
	sealed, err := Seal(k.wrappingKey(), k.config.Portal, number, key)
	if err != nil {
		return err
	}
	return shardtx.Run(ctx, k.config.Database, number, func(tx pgx.Tx) error {
		_, err := sqlc.New(tx).CreateCountryShardKey(ctx,
			sqlc.CreateCountryShardKeyParams{
				Portal: string(k.config.Portal), SealedKey: sealed,
				CountryShardID: number, TenantID: k.config.TenantID,
				Process: k.config.Process,
			})
		if err != nil {
			return fmt.Errorf("create country_shard key: %w", err)
		}
		return nil
	})
}

func (k *Keyring) holds(number int32) bool {
	for _, shard := range k.config.Shards.Held() {
		if int32(shard.CountryShardID) == number {
			return true
		}
	}
	return false
}

func (k *Keyring) wrappingKey() [32]byte {
	return k.config.TenantSubkey("country-shard-key")
}

// Seal encrypts the key of a number for one tenant. A key that moves to
// another tenant is opened there with the old tenant's key and sealed again.
func Seal(
	wrapping [32]byte, portal Portal, number int32, key [32]byte,
) ([]byte, error) {
	sealed, err := credentials.EncryptBound(
		wrapping, key[:], binding(portal, number),
	)
	if err != nil {
		return nil, fmt.Errorf("seal country_shard key: %w", err)
	}
	return sealed, nil
}

// Open reverses Seal. It fails for another portal, number, or wrapping key.
func Open(
	wrapping [32]byte, portal Portal, number int32, sealed []byte,
) ([32]byte, error) {
	var key [32]byte
	plaintext, err := credentials.DecryptBound(
		wrapping, sealed, binding(portal, number),
	)
	if err != nil {
		return key, fmt.Errorf("open country_shard key: %w", err)
	}
	if len(plaintext) != len(key) {
		return key, fmt.Errorf("country_shard key is %d bytes", len(plaintext))
	}
	copy(key[:], plaintext)
	return key, nil
}

func binding(portal Portal, number int32) []byte {
	return []byte(string(portal) + "\x00" + strconv.Itoa(int(number)))
}
