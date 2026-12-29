package runtimestore

import (
	"encoding"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

type command func(tx *Tx, args []string) (any, error)

// A command that reads runs one statement, so it needs no transaction. A nil reply is redis.Nil.
var reads = map[string]command{
	"ping": func(tx *Tx, _ []string) (any, error) {
		tx.row(`SELECT 1`, nil, new(int))
		return "PONG", nil
	},
	"get":    func(tx *Tx, args []string) (any, error) { return tx.reply(args[0], ""), nil },
	"hget":   func(tx *Tx, args []string) (any, error) { return tx.reply(args[0], args[1]), nil },
	"exists": func(tx *Tx, args []string) (any, error) { return tx.Exists(args...), nil },
	"mget": func(tx *Tx, args []string) (any, error) {
		values := make([]any, len(args))
		for i, key := range args {
			values[i] = tx.reply(key, "")
		}
		return values, nil
	},
	"ttl": func(tx *Tx, args []string) (any, error) {
		left := int64(-2)
		tx.row(`SELECT CASE WHEN expires_at IS NULL THEN -1 ELSE (expires_at-?+500)/1000 END FROM entries WHERE key=? AND `+live+` LIMIT 1`,
			[]any{tx.now, args[0], tx.now}, &left)
		return left, nil
	},
	"type": func(tx *Tx, args []string) (any, error) {
		kind := "none"
		tx.row(`SELECT CASE WHEN field='' THEN 'string' ELSE 'hash' END FROM entries WHERE key=? AND `+live+` LIMIT 1`, []any{args[0], tx.now}, &kind)
		return kind, nil
	},
	"keys": func(tx *Tx, args []string) (any, error) {
		return tx.keys(args[0])
	},
	"scan": func(tx *Tx, args []string) (any, error) { // One page has all keys, so there is no second one.
		if len(args) < 3 || args[0] != "0" || strings.ToLower(args[1]) != "match" {
			return nil, errors.New("runtimestore: invalid SCAN")
		}
		return tx.keys(args[2])
	},
	"zrange": func(tx *Tx, args []string) (any, error) {
		if !slices.Equal(args[1:], []string{"0", "-1"}) {
			return nil, errors.New("runtimestore: ZRANGE only returns all members")
		}
		return tx.Members(args[0]), nil
	},
}

var writes = map[string]command{
	"set": func(tx *Tx, args []string) (any, error) {
		var ttl time.Duration
		var add, replace, keep bool
		for i := 2; i < len(args); i++ {
			switch option := strings.ToLower(args[i]); option {
			case "nx":
				add = true
			case "xx":
				replace = true
			case "keepttl":
				keep = true
			case "ex", "px":
				i++
				n, err := strconv.ParseInt(args[min(i, len(args)-1)], 10, 64)
				if err != nil || n <= 0 {
					return nil, errors.New("runtimestore: invalid expire time in SET")
				}
				ttl = time.Duration(n) * map[string]time.Duration{"ex": time.Second, "px": time.Millisecond}[option]
			default:
				return nil, fmt.Errorf("runtimestore: SET does not support %s", option)
			}
		}
		if add || replace {
			if exists := tx.Exists(args[0]) > 0; add && exists || replace && !exists {
				return nil, nil
			}
		}
		if keep {
			tx.exec(`UPDATE entries SET value=? WHERE key=? AND field='' AND `+live, args[1], args[0], tx.now)
			return "OK", nil
		}
		tx.Set(args[0], args[1], ttl)
		return "OK", nil
	},
	"getdel": func(tx *Tx, args []string) (any, error) {
		value := tx.reply(args[0], "")
		tx.Del(args[0])
		return value, nil
	},
	"del":    func(tx *Tx, args []string) (any, error) { return tx.Del(args...), nil },
	"unlink": func(tx *Tx, args []string) (any, error) { return tx.Del(args...), nil },
	"incr":   func(tx *Tx, args []string) (any, error) { return tx.Incr(args[0]), nil },
	"decr":   func(tx *Tx, args []string) (any, error) { return tx.add(args[0], -1), nil },
	"incrby": func(tx *Tx, args []string) (any, error) {
		by, err := strconv.ParseInt(args[1], 10, 64)
		if err != nil {
			return nil, err
		}
		return tx.add(args[0], by), nil
	},
	"expire": func(tx *Tx, args []string) (any, error) {
		seconds, err := strconv.ParseInt(args[1], 10, 64)
		if err != nil || len(args) != 2 {
			return nil, errors.New("runtimestore: invalid EXPIRE")
		}
		return tx.Expire(args[0], time.Duration(seconds)*time.Second), nil
	},
	"hset": func(tx *Tx, args []string) (any, error) {
		for pair := range slices.Chunk(args[1:], 2) {
			tx.Put(args[0], pair[0], pair[1])
		}
		return int64(len(args) / 2), nil
	},
	"hdel":    func(tx *Tx, args []string) (any, error) { return tx.Remove(args[0], args[1:]...), nil },
	"zrem":    func(tx *Tx, args []string) (any, error) { return tx.Remove(args[0], args[1:]...), nil },
	"evalsha": func(tx *Tx, args []string) (any, error) { return runScript(tx, args) },
}

// text is the form in which go-redis sends an argument.
func text(arg any) (string, error) {
	switch v := arg.(type) {
	case nil:
		return "", nil
	case string:
		return v, nil
	case []byte:
		return string(v), nil
	case bool:
		if v {
			return "1", nil
		}
		return "0", nil
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		return fmt.Sprint(v), nil
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64), nil
	case time.Duration:
		return strconv.FormatInt(v.Nanoseconds(), 10), nil
	case encoding.BinaryMarshaler:
		b, err := v.MarshalBinary()
		return string(b), err
	}
	return "", fmt.Errorf("runtimestore: cannot store a value of the type %T", arg)
}

// answer sets the result of a command. A wrong pair of command and reply is a defect of this package.
func answer(cmd redis.Cmder, reply any) error {
	if set, ok := cmd.(*redis.BoolCmd); ok { // SET with NX, and EXPIRE.
		set.SetVal(reply == "OK" || reply == int64(1))
		return nil
	}
	if reply == nil {
		return redis.Nil
	}
	switch cmd := cmd.(type) {
	case *redis.Cmd:
		cmd.SetVal(reply)
		return nil
	case *redis.StringCmd:
		if v, ok := reply.(string); ok {
			cmd.SetVal(v)
			return nil
		}
	case *redis.StatusCmd:
		if v, ok := reply.(string); ok {
			cmd.SetVal(v)
			return nil
		}
	case *redis.IntCmd:
		if v, ok := reply.(int64); ok {
			cmd.SetVal(v)
			return nil
		}
	case *redis.DurationCmd: // TTL. The two negative replies have no unit.
		if v, ok := reply.(int64); ok {
			if v > 0 {
				v *= int64(time.Second)
			}
			cmd.SetVal(time.Duration(v))
			return nil
		}
	case *redis.SliceCmd:
		if v, ok := reply.([]any); ok {
			cmd.SetVal(v)
			return nil
		}
	case *redis.ScanCmd:
		if v, ok := reply.([]string); ok {
			cmd.SetVal(v, 0)
			return nil
		}
	case *redis.StringSliceCmd:
		if v, ok := reply.([]string); ok {
			cmd.SetVal(v)
			return nil
		}
	}
	return fmt.Errorf("runtimestore: %s cannot answer %T", cmd.Name(), cmd)
}
