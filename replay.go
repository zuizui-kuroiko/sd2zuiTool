package main

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// player は参加者の識別番号と陣営を保持する。id は操作枠番号とは異なる。
type player struct {
	id       int
	Name     string `json:"PlayerName"`
	Alliance string `json:"PlayerAlliance"`
	Observer string `json:"PlayerObserver"`
}

// departure はフラグが立った時点と、陣営内での1始まりの表示番号を表す。
type departure struct {
	tick, slot, number int
	name, side         string
	ally, resumed      bool
}

// replay は再生開始を Tick 0 とし、戦闘開始を別に保持する。
type replay struct {
	rate, start int
	events      []departure
}

// roster は記録者の枠と、陣営ごとに参加者番号で並べた操作枠を返す。
func roster(body []byte) ([]player, int, int, error) {
	var header struct {
		Game struct {
			Rate  int `json:"TickRate,string"`
			Count int `json:"NbPlayersAndIA,string"`
			AI    int `json:"NbIA,string"`
		}
		Local *int `json:"ingamePlayerId"`
	}
	if err := json.Unmarshal(body, &header); err != nil {
		return nil, 0, 0, err
	}
	g := header.Game
	if g.Rate <= 0 || g.Count < 1 || g.Count > 32 || g.AI != 0 ||
		header.Local == nil || *header.Local < 0 || *header.Local >= g.Count {
		return nil, 0, 0, fmt.Errorf("未対応の参加者構成または不正な試合設定")
	}

	var fields map[string]json.RawMessage
	if err := json.Unmarshal(body, &fields); err != nil {
		return nil, 0, 0, err
	}
	var players []player
	for key, raw := range fields {
		suffix, ok := strings.CutPrefix(key, "player_")
		if !ok {
			continue
		}
		id, err := strconv.Atoi(suffix)
		p := player{id: id}
		if err != nil || id < 0 || json.Unmarshal(raw, &p) != nil ||
			p.Observer != "0" || (p.Alliance != "0" && p.Alliance != "1") || p.Name == "" {
			return nil, 0, 0, fmt.Errorf("参加者を特定できません: %q", key)
		}
		players = append(players, p)
	}
	if len(players) != g.Count {
		return nil, 0, 0, fmt.Errorf("参加者数が試合設定と一致しません")
	}
	slices.SortFunc(players, func(a, b player) int {
		if a.Alliance != b.Alliance {
			return strings.Compare(a.Alliance, b.Alliance)
		}
		return a.id - b.id
	})
	return players, *header.Local, g.Rate, nil
}

// records は未読部分を指す。レコード長はビッグエンディアン、本文はリトルエンディアン。
type records []byte

// take は想定したタグと長さを確認してから本文を切り出す。
func (r *records) take(tag string) ([]byte, error) {
	b := *r
	if len(b) < 16 || string(b[:4]) != tag {
		return nil, fmt.Errorf("%s レコードがありません", tag)
	}
	size := binary.BigEndian.Uint32(b[8:12])
	if uint64(size) > uint64(len(b)-16) {
		return nil, fmt.Errorf("%s レコードが途中で切れています", tag)
	}
	end := 16 + int(size)
	*r = b[end:]
	return b[16:end], nil
}

// analyze は無操作時間ではなく、各 Tick の endt に立つビットから離脱候補を拾う。
func analyze(data []byte) (replay, error) {
	be, le := binary.BigEndian, binary.LittleEndian
	if len(data) < 16 || string(data[:4]) != "ESAV" || be.Uint32(data[4:]) != 3 ||
		uint64(be.Uint32(data[8:])) != uint64(len(data)) {
		return replay{}, fmt.Errorf("RPL3 のヘッダーまたはファイルサイズが不正です")
	}
	stream := records(data[16:])
	if _, err := stream.take("modd"); err != nil {
		return replay{}, err
	}
	header, err := stream.take("rply")
	if err != nil {
		return replay{}, err
	}
	players, local, rate, err := roster(header)
	if err != nil {
		return replay{}, err
	}
	r := replay{rate: rate, start: -1}
	lastInput := make([]int, len(players))
	for tick := 0; len(stream) >= 4 && string(stream[:4]) != "rslt"; tick++ {
		star, err := stream.take("star")
		if err != nil {
			return replay{}, err
		}
		if len(star) < 8 || int(le.Uint32(star)) != tick ||
			uint64(le.Uint32(star[4:]))*26 != uint64(len(star)-8) {
			return replay{}, fmt.Errorf("tick %d: star の形式が不正です", tick)
		}
		// 配置終了と戦闘開始の遷移は、同じ Tick 内の複数の進行記録に混在する。
		for b := star[8:]; len(b) > 0; b = b[26:] {
			if le.Uint32(b) == 5 && le.Uint32(b[10:]) == 0x34 && le.Uint32(b[14:]) == 0x35 {
				r.start = tick
			}
		}
		for i := range players {
			p, err := stream.take("pact")
			if err != nil {
				return replay{}, err
			}
			if len(p) < 14 || int(le.Uint32(p)) != tick || int(le.Uint32(p[4:])) != i ||
				int(le.Uint16(p[12:])) != len(p)-14 || (le.Uint32(p[8:]) == 0) != (len(p) == 14) {
				return replay{}, fmt.Errorf("tick %d: 枠 %d の操作記録が不正です", tick, i)
			}
			if len(p) > 14 {
				lastInput[i] = tick
			}
		}
		end, err := stream.take("endt")
		if err != nil {
			return replay{}, err
		}
		if len(end) != 12 || int(le.Uint32(end)) != tick || le.Uint64(end[4:])>>len(players) != 0 {
			return replay{}, fmt.Errorf("tick %d: endt の形式または対象枠が不正です", tick)
		}
		mask := le.Uint32(end[4:])
		if mask == 0 {
			continue
		}
		number := 0
		for i, p := range players {
			if i == 0 || p.Alliance != players[i-1].Alliance {
				number = 0
			}
			number++
			if mask&(1<<i) == 0 {
				continue
			}
			side := "連合軍"
			if p.Alliance == "1" {
				side = "枢軸軍"
			}
			r.events = append(r.events, departure{
				tick: tick, slot: i, number: number, name: p.Name, side: side,
				ally: p.Alliance == players[local].Alliance,
			})
		}
	}
	result, err := stream.take("rslt")
	if err != nil || len(stream) != 0 || !json.Valid(result) || r.start < 0 {
		return replay{}, fmt.Errorf("戦闘開始または試合終了を確認できません")
	}
	for j, e := range r.events {
		r.events[j].resumed = lastInput[e.slot] > e.tick
	}
	return r, nil
}
