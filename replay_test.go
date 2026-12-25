package main

import (
	"encoding/binary"
	"fmt"
	"slices"
	"testing"
)

// sample は戦闘開始時と次の Tick に離脱フラグを指定できる架空の10対10を作る。
func sample(local int, first, second uint32) []byte {
	be, le := binary.BigEndian, binary.LittleEndian
	data := make([]byte, 16)
	copy(data, "ESAV")
	be.PutUint32(data[4:], 3)

	// 各レコードのヘッダーを書き込み、本文を埋める領域を返す。
	record := func(tag string, size int) []byte {
		offset := len(data)
		data = append(data, make([]byte, 16+size)...)
		copy(data[offset:], tag)
		be.PutUint32(data[offset+8:], uint32(size))
		return data[offset+16:]
	}

	record("modd", 0)
	header := fmt.Sprintf(`{"game":{"TickRate":"10","NbPlayersAndIA":"20","NbIA":"0"},"ingamePlayerId":%d`, local)
	for slot := range 20 {
		// 両陣営の参加者番号を交互に割り当て、操作枠の順序とは異なるようにする。
		id := 2*(slot%10) + slot/10
		header += fmt.Sprintf(`,"player_%d":{"PlayerName":"Player %02d","PlayerAlliance":"%d","PlayerObserver":"0"}`, id, slot+1, slot/10)
	}
	header += "}"
	copy(record("rply", len(header)), header)

	for tick, mask := range []uint32{0, first, second} {
		var star []byte
		if tick == 1 {
			star = record("star", 8+26)
			le.PutUint32(star[4:], 1)
			le.PutUint32(star[8:], 5)
			le.PutUint32(star[18:], 0x34)
			le.PutUint32(star[22:], 0x35)
		} else {
			star = record("star", 8)
		}
		le.PutUint32(star, uint32(tick))
		for slot := range 20 {
			// 最後の Tick で枢軸軍1番だけが操作する。
			var pact []byte
			if tick == 2 && slot == 10 {
				pact = record("pact", 15)
				le.PutUint32(pact[8:], 1)
				le.PutUint16(pact[12:], 1)
				pact[14] = 1
			} else {
				pact = record("pact", 14)
			}
			le.PutUint32(pact, uint32(tick))
			le.PutUint32(pact[4:], uint32(slot))
		}
		end := record("endt", 12)
		le.PutUint32(end, uint32(tick))
		le.PutUint32(end[4:], mask)
	}
	copy(record("rslt", 2), "{}")
	be.PutUint32(data[8:], uint32(len(data)))
	return data
}

// 戦闘開始後の離脱候補を、記録者から見た敵軍の番号と再生・戦闘の両時刻で示す。
func TestDepartureTime(t *testing.T) {
	r, err := analyze(sample(10, 0, 1<<4))
	if err != nil {
		t.Fatal(err)
	}
	if len(r.events) != 1 {
		t.Fatalf("離脱候補は1件のはず: %+v", r.events)
	}
	e := r.events[0]
	if e.name != "Player 05" || e.side != "連合軍" || e.number != 5 || e.ally || e.resumed {
		t.Fatalf("連合軍5番の敵軍と一致しません: %+v", e)
	}
	if got := clock(e.tick, r.rate); got != "00:00.2" {
		t.Errorf("再生時刻: %s", got)
	}
	if got := clock(e.tick-r.start, r.rate); got != "00:00.1" {
		t.Errorf("戦闘時刻: %s", got)
	}
}

// 1時間を超えても経過時間を分・秒で表示する。
func TestClockOverAnHour(t *testing.T) {
	if got := clock(37663, 10); got != "62:46.3" {
		t.Errorf("再生時刻: %s", got)
	}
}

// 両陣営から候補が出たら、陣営ごとに番号を振り直して時刻順に返す。
func TestBothSides(t *testing.T) {
	r, err := analyze(sample(0, 1<<13, 1<<9))
	if err != nil {
		t.Fatal(err)
	}
	want := []departure{
		{tick: 1, slot: 13, number: 4, name: "Player 14", side: "枢軸軍"},
		{tick: 2, slot: 9, number: 10, name: "Player 10", side: "連合軍", ally: true},
	}
	if !slices.Equal(r.events, want) || r.start != 1 {
		t.Fatalf("戦闘開始または候補が不一致: %+v", r)
	}
}

// 操作が途絶えても終了フラグがない枠は離脱候補に含めない。
func TestSilenceAlone(t *testing.T) {
	r, err := analyze(sample(10, 0, 0))
	if err != nil || len(r.events) != 0 {
		t.Fatalf("離脱候補なしを期待: %+v, %v", r, err)
	}
}

// 同時にフラグが立った場合は全員を返し、その後も入力がある枠だけを要確認とする。
func TestConcurrentDepartures(t *testing.T) {
	r, err := analyze(sample(10, 1<<4|1<<10, 0))
	if err != nil || len(r.events) != 2 || r.events[0].resumed || !r.events[1].resumed ||
		r.events[1].side != "枢軸軍" || r.events[1].number != 1 || !r.events[1].ally {
		t.Fatalf("同時離脱の判定が不一致: %+v, %v", r, err)
	}
}

// 試合結果が途中で切れていたら途中までの結果を正常な解析結果として返さない。
func TestIncompleteReplay(t *testing.T) {
	b := sample(10, 1<<4, 0)
	b = b[:len(b)-1]
	binary.BigEndian.PutUint32(b[8:], uint32(len(b)))
	if _, err := analyze(b); err == nil {
		t.Fatal("破損したリプレイを受け付けました")
	}
}
