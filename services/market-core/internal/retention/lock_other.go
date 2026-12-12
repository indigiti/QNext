//go:build !linux

package retention

import "errors"

func sharedLock(root string) (func(), error) {
	return nil, errors.New("online historical retention requires Linux")
}
