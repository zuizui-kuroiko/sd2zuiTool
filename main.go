// sd2zuiTool は Steel Division 2 のリプレイから対戦離脱の候補を表示する。
package main

import (
	"bufio"
	"fmt"
	"os"
	"runtime"
)

// clock は Tick を再生速度に依存しない分:秒に換算する。
func clock(tick, rate int) string {
	tenths := (int64(tick)*10 + int64(rate)/2) / int64(rate)
	return fmt.Sprintf("%02d:%02d.%d", tenths/600, tenths/10%60, tenths%10)
}

// report は途中までしか読めない試合を「離脱なし」として表示しない。
func report(path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	r, err := analyze(data)
	if err != nil {
		return err
	}

	fmt.Printf("%s  対戦離脱候補: %d件（時刻は概算）\n", path, len(r.events))
	for _, e := range r.events {
		battle := "配置中"
		if e.tick >= r.start {
			battle = clock(e.tick-r.start, r.rate)
		}
		relation := "敵軍"
		if e.ally {
			relation = "自軍"
		}
		note := ""
		if e.resumed {
			note = "（後続入力あり・要確認）"
		}
		fmt.Printf("  再生 %s  戦闘 %s  %s %2d番（%s）  %q%s\n",
			clock(e.tick, r.rate), battle, e.side, e.number, relation, e.name, note)
	}
	return nil
}

// main は指定された各試合を独立に処理し、失敗したファイルがあれば異常終了する。
func main() {
	status := 0
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "使い方: sd2zuiTool <リプレイ.rpl3> ...")
		status = 2
	}
	for _, path := range os.Args[1:] {
		if err := report(path); err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", path, err)
			status = 1
		}
	}
	if runtime.GOOS == "windows" {
		fmt.Fprint(os.Stderr, "\nEnterキーを押すと終了します...")
		bufio.NewScanner(os.Stdin).Scan()
	}
	os.Exit(status)
}
