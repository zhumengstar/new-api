package model

import (
	"math"
	"testing"

	"github.com/QuantumNous/new-api/common"
)

func TestNormalizeChannelBaseURLForBalance(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"https://api.terrakinc.com/", "https://api.terrakinc.com"},
		{"  HTTPS://API.TERRAKINC.COM/// ", "https://api.terrakinc.com"},
		{"", ""},
	}
	for _, tc := range cases {
		if got := NormalizeChannelBaseURLForBalance(tc.in); got != tc.want {
			t.Fatalf("NormalizeChannelBaseURLForBalance(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestCollectSameAddressAndDeductMemoryCache(t *testing.T) {
	origMem := common.MemoryCacheEnabled
	common.MemoryCacheEnabled = true
	defer func() { common.MemoryCacheEnabled = origMem }()

	urlA := "https://api.terrakinc.com"
	urlASlash := "https://api.terrakinc.com/"
	urlB := "https://zzone.cc.cd"

	channelSyncLock.Lock()
	origMap := channelsIDM
	channelsIDM = map[int]*Channel{
		574: {Id: 574, BaseURL: &urlA, Balance: 10.0, BalanceUpdatedTime: 1000},
		586: {Id: 586, BaseURL: &urlASlash, Balance: 10.0, BalanceUpdatedTime: 1000},
		588: {Id: 588, BaseURL: &urlB, Balance: 5.0, BalanceUpdatedTime: 1000},
		599: {Id: 599, BaseURL: &urlA, Balance: 0.0, BalanceUpdatedTime: 0}, // uninitialized balance
	}
	channelSyncLock.Unlock()
	defer func() {
		channelSyncLock.Lock()
		channelsIDM = origMap
		channelSyncLock.Unlock()
	}()

	ids := CollectSameAddressChannelIDs(574)
	idSet := make(map[int]bool, len(ids))
	for _, id := range ids {
		idSet[id] = true
	}
	if !idSet[574] || !idSet[586] || !idSet[599] || idSet[588] {
		t.Fatalf("unexpected CollectSameAddressChannelIDs(574): %v", ids)
	}

	DeductChannelBalanceByCost(574, 0.25)

	channelSyncLock.RLock()
	b574 := channelsIDM[574].Balance
	b586 := channelsIDM[586].Balance
	b588 := channelsIDM[588].Balance
	b599 := channelsIDM[599].Balance
	channelSyncLock.RUnlock()

	if math.Abs(b574-9.75) > 1e-9 || math.Abs(b586-9.75) > 1e-9 {
		t.Fatalf("expected 574 and 586 to both deduct to 9.75, got 574=%.4f 586=%.4f", b574, b586)
	}
	if math.Abs(b588-5.0) > 1e-9 {
		t.Fatalf("expected unrelated 588 balance unchanged at 5.0, got %.4f", b588)
	}
	if math.Abs(b599-0.0) > 1e-9 {
		t.Fatalf("expected uninitialized 599 (balance_updated_time=0) unchanged at 0.0, got %.4f", b599)
	}
}
