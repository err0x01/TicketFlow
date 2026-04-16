package main

import (
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
)

var (
	user32               = windows.NewLazyDLL("user32.dll")
	procGetAsyncKeyState = user32.NewProc("GetAsyncKeyState")
)

const (
	KEY_ALT = 0x12
	KEY_C   = 0x43
	KEY_T   = 0x54
	KEY_I   = 0x49
	KEY_L   = 0x4C
	KEY_4   = 0x34
	KEY_5   = 0x35
	KEY_H   = 0x48
	KEY_Y   = 0x59
	KEY_K   = 0x4B
)

type EarnEvent struct {
	amount float64
	is4    bool
	hour   int
}

type HourStat struct {
	target float64
	earned float64
	count4 int
	count5 int
}

type KeyCounter struct {
	sync.RWMutex
	price4  float64
	price5  float64
	hourly  map[int]*HourStat
	history []EarnEvent
}

func NewKeyCounter() *KeyCounter {
	return &KeyCounter{
		price4:  4.0,
		price5:  5.5,
		hourly:  make(map[int]*HourStat),
		history: []EarnEvent{},
	}
}

func (kc *KeyCounter) AddMoney(amount float64, is4 bool, target float64) {
	kc.Lock()
	defer kc.Unlock()
	hour := time.Now().Hour()
	if _, ok := kc.hourly[hour]; !ok {
		kc.hourly[hour] = &HourStat{target: target}
	}
	stat := kc.hourly[hour]
	stat.earned += amount
	if is4 {
		stat.count4++
	} else {
		stat.count5++
	}
	kc.history = append(kc.history, EarnEvent{amount, is4, hour})
	fmt.Printf("\r[+] Заработано %.2f руб | Общая сумма %.2f руб          ", amount, stat.earned)
}

func (kc *KeyCounter) UndoLast() {
	kc.Lock()
	defer kc.Unlock()
	if len(kc.history) == 0 {
		return
	}
	last := kc.history[len(kc.history)-1]
	kc.history = kc.history[:len(kc.history)-1]
	stat := kc.hourly[last.hour]
	stat.earned -= last.amount
	if last.is4 && stat.count4 > 0 {
		stat.count4--
	}
	if !last.is4 && stat.count5 > 0 {
		stat.count5--
	}
	fmt.Printf("\r[-] Откат %.2f руб | Общая сумма %.2f руб          ", last.amount, stat.earned)
}

func (kc *KeyCounter) GetHourlyStat(hour int) *HourStat {
	kc.RLock()
	defer kc.RUnlock()
	if stat, ok := kc.hourly[hour]; ok {
		return stat
	}
	return &HourStat{}
}

func (kc *KeyCounter) TotalEarned() float64 {
	kc.RLock()
	defer kc.RUnlock()
	total := 0.0
	for _, s := range kc.hourly {
		total += s.earned
	}
	return total
}

func (kc *KeyCounter) PrintStatsScreen() {
	kc.RLock()
	defer kc.RUnlock()
	cmd := exec.Command("cmd", "/c", "cls")
	cmd.Stdout = os.Stdout
	cmd.Run()
	fmt.Println(strings.Repeat("=", 100))
	fmt.Println("Доступные комбинации клавиш:")
	fmt.Println("  Alt + K + L -> Выход")
	fmt.Println("  Alt + T + I -> Запуск/остановка таймера ожидания")
	fmt.Println("  Alt + T + H -> Статистика по часам")
	fmt.Println("  Alt + C + 4 -> Добавить 4 рубля и снять тикет")
	fmt.Println("  Alt + C + 5 -> Добавить 5.5 рубля и ждать ответ")
	fmt.Println("  Alt + C + Y -> Отменить последний добавленный заработок")
	fmt.Println(strings.Repeat("=", 100))
	fmt.Println("[Статистика по часам]")
	fmt.Println("Нижняя строка: показывает статистику по часам ")

	if len(kc.hourly) == 0 {
		fmt.Println("Нет данных")
		fmt.Println(strings.Repeat("=", 100))
		return
	}

	minHour := 23
	maxHour := 0
	for h := range kc.hourly {
		if h < minHour {
			minHour = h
		}
		if h > maxHour {
			maxHour = h
		}
	}

	total := 0.0
	for h := minHour; h <= maxHour; h++ {
		stat := kc.GetHourlyStat(h)
		total += stat.earned
	}
	fmt.Printf("С %02d:00 по %02d:59 всего заработано: %.2f руб\n", minHour, maxHour, total)
	fmt.Println(strings.Repeat("-", 100))
	fmt.Println("Подробная статистика по часам:")
	for h := minHour; h <= maxHour; h++ {
		stat := kc.GetHourlyStat(h)
		fmt.Printf("%02d:00 - %02d:59 : Цель %.2f руб, заработано %.2f руб, Alt+C+4: %d, Alt+C+5: %d\n",
			h, h, stat.target, stat.earned, stat.count4, stat.count5)
		fmt.Println(strings.Repeat("=", 100))
	}
}

func (kc *KeyCounter) PrintFinalStats() {
	fmt.Println("\n" + strings.Repeat("=", 100))
	fmt.Printf("[ФИНАЛ] Программа завершена в %s\n", time.Now().Format("15:04:05"))
	kc.PrintStatsScreen()
	fmt.Println(strings.Repeat("=", 50))
}

func isKeyPressed(keyCode int) bool {
	state, _, _ := procGetAsyncKeyState.Call(uintptr(keyCode))
	return state&0x8000 != 0
}

type Timer struct {
	sync.Mutex
	active      bool
	stopChan    chan struct{}
	baseSeconds int
	counter     *KeyCounter
	targetHour  float64
	onFinish    func(finishedByTimer bool)
}

func NewTimer(baseSeconds int, counter *KeyCounter, targetHour float64, onFinish func(finishedByTimer bool)) *Timer {
	return &Timer{
		stopChan:    make(chan struct{}),
		baseSeconds: baseSeconds,
		counter:     counter,
		targetHour:  targetHour,
		onFinish:    onFinish,
	}
}

func (t *Timer) Start() {
	t.Lock()
	if t.active {
		t.stopChan <- struct{}{}
		t.active = false
		t.Unlock()
		cmd := exec.Command("cmd", "/c", "cls")
		cmd.Stdout = os.Stdout
		cmd.Run()
		fmt.Println("[ТАЙМЕР] Таймер остановлен пользователем")
		printMenu()
		t.onFinish(false)
		return
	}
	t.active = true
	t.stopChan = make(chan struct{})
	t.Unlock()

	go func() {
		baseStart := time.Now()
		for {
			select {
			case <-t.stopChan:
				t.Lock()
				t.active = false
				t.Unlock()
				return
			default:
				elapsed := int(time.Since(baseStart).Seconds())
				remaining := t.baseSeconds - elapsed
				if remaining <= 0 {
					cmd := exec.Command("cmd", "/c", "cls")
					cmd.Stdout = os.Stdout
					cmd.Run()
					fmt.Print("\a")
					fmt.Println("[ТАЙМЕР] Время ожидания завершено!")
					printMenu()
					t.Lock()
					t.active = false
					t.Unlock()
					t.onFinish(true)
					return
				}

				min := remaining / 60
				sec := remaining % 60

				now := time.Now()
				secFromHour := now.Minute()*60 + now.Second()
				expectedEarn := t.targetHour * (float64(secFromHour) / 3600.0)

				hour := now.Hour()
				stat := t.counter.GetHourlyStat(hour)
				actualEarn := stat.earned
				diff := actualEarn - expectedEarn
				diffSec := int(diff / (t.targetHour / 3600.0))
				diffMin := diffSec / 60
				diffSec = diffSec % 60

				status := ""
				if actualEarn > 0 {
					if diff >= 0 {
						status = fmt.Sprintf("обгоняете на %02d:%02d", diffMin, diffSec)
					} else {
						status = fmt.Sprintf("отстаете на %02d:%02d", -diffMin, -diffSec)
					}
				}

				fmt.Printf("\r[БАЗОВОЕ] Осталось: %02d:%02d | Уже заработано: %.2f руб, должно быть: %.2f руб, %s          ",
					min, sec, actualEarn, expectedEarn, status)
				time.Sleep(1 * time.Second)
			}
		}
	}()
}

func printMenu() {
	fmt.Println(strings.Repeat("=", 100))
	fmt.Println("Доступные комбинации клавиш:")
	fmt.Println("  Alt + K + L -> Выход")
	fmt.Println("  Alt + T + I -> Запуск/остановка таймера ожидания")
	fmt.Println("  Alt + T + H -> Статистика по часам")
	fmt.Println("  Alt + C + 4 -> Добавить 4 рубля")
	fmt.Println("  Alt + C + 5 -> Добавить 5.5 рублей")
	fmt.Println("  Alt + C + Y -> Отменить последний добавленный заработок")
	fmt.Println(strings.Repeat("=", 100))
}

func main() {
	counter := NewKeyCounter()

	var rubPerHour float64
	for {
		fmt.Print("Укажите ставку в час (руб): ")
		fmt.Scan(&rubPerHour)
		if rubPerHour < 1 {
			fmt.Println("Значение надо указывать от 1 включительно")
		} else if rubPerHour > 1000000 {
			fmt.Println("Слишком большое значение")
		} else {
			break
		}
	}

	var msgsPerTicket int
	for {
		fmt.Println(strings.Repeat("-", 100))
		fmt.Println("Сколько сообщений уходит на один тикет?\nЕсли оплата не за сообщения, ставьте 1. Если за сообщения, укажите их (примерное) количество.\nОпределит базовое время ожидания ответа на ваше сообщение. Если ответа нет, отложите тикет.")
		fmt.Println(strings.Repeat("-", 100))
		fmt.Print("Введите количество сообщений на тикет: ")
		fmt.Scan(&msgsPerTicket)
		if msgsPerTicket < 1 {
			fmt.Println("Минимум 1 сообщения на тикет")
		} else if msgsPerTicket > 10000 {
			fmt.Println("Максимум 10000 сообщений на тикет")
		} else {
			break
		}
	}

	waitPerTicket := (60.0 / (rubPerHour / 5.5 / float64(msgsPerTicket))) - 1.0
	if waitPerTicket < 0 {
		waitPerTicket = 0
	}
	baseSeconds := int(waitPerTicket * 60)
	fmt.Printf("Примерное базовое время ожидания на один тикет: %d мин %d сек\n", baseSeconds/60, baseSeconds%60)

	timer := NewTimer(baseSeconds, counter, rubPerHour, func(finishedByTimer bool) {})

	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM)
	go func() {
		for range sigChan {
		}
	}()

	// "Уже заработано" каждую секунду вне таймера
	go func() {
		for {
			time.Sleep(1 * time.Second)
			if !timer.active {
				now := time.Now()
				hour := now.Hour()
				stat := counter.GetHourlyStat(hour)
				secFromHour := now.Minute()*60 + now.Second()
				expectedEarn := rubPerHour * (float64(secFromHour) / 3600.0)
				diff := stat.earned - expectedEarn
				diffSec := int(diff / (rubPerHour / 3600.0))
				diffMin := diffSec / 60
				diffSec = diffSec % 60
				status := ""
				if stat.earned > 0 {
					if diff >= 0 {
						status = fmt.Sprintf("обгоняете на %02d:%02d", diffMin, diffSec)
					} else {
						status = fmt.Sprintf("отстаете на %02d:%02d", -diffMin, -diffSec)
					}
				}
				fmt.Printf("\r[%02d:%02d:%02d] Уже заработано: %.2f руб, должно быть: %.2f руб, %s          ",
					now.Hour(), now.Minute(), now.Second(), stat.earned, expectedEarn, status)
			}
		}
	}()

	fmt.Println(strings.Repeat("=", 100))
	fmt.Println("[СТАРТ] Программа запущена")
	printMenu()

	var exitStage, tiStage, c4Stage, c5Stage, hStage, yStage int
	for {
		alt := isKeyPressed(KEY_ALT)
		c := isKeyPressed(KEY_C)
		t := isKeyPressed(KEY_T)
		i := isKeyPressed(KEY_I)
		k := isKeyPressed(KEY_K)
		l := isKeyPressed(KEY_L)
		n4 := isKeyPressed(KEY_4)
		n5 := isKeyPressed(KEY_5)
		h := isKeyPressed(KEY_H)
		y := isKeyPressed(KEY_Y)

		// Alt+K+L
		if alt {
			switch exitStage {
			case 0:
				if k {
					exitStage = 1
				}
			case 1:
				if l {
					counter.PrintFinalStats()
					os.Exit(0)
				}
				if !k {
					exitStage = 0
				}
			}
		} else {
			exitStage = 0
		}

		// Alt+T+I
		if alt {
			switch tiStage {
			case 0:
				if t {
					tiStage = 1
				}
			case 1:
				if i {
					timer.Start()
					tiStage = 0
					time.Sleep(200 * time.Millisecond)
				}
				if !t {
					tiStage = 0
				}
			}
		} else {
			tiStage = 0
		}

		// Alt+T+H
		if alt {
			switch hStage {
			case 0:
				if t {
					hStage = 1
				}
			case 1:
				if h {
					counter.PrintStatsScreen()
					hStage = 0
					time.Sleep(200 * time.Millisecond)
				}
				if !t {
					hStage = 0
				}
			}
		} else {
			hStage = 0
		}

		// Alt+C+4
		if alt {
			switch c4Stage {
			case 0:
				if c {
					c4Stage = 1
				}
			case 1:
				if n4 {
					counter.AddMoney(4, true, rubPerHour)
					c4Stage = 0
					time.Sleep(200 * time.Millisecond)
				}
				if !c {
					c4Stage = 0
				}
			}
		} else {
			c4Stage = 0
		}

		// Alt+C+5
		if alt {
			switch c5Stage {
			case 0:
				if c {
					c5Stage = 1
				}
			case 1:
				if n5 {
					counter.AddMoney(5.5, false, rubPerHour)
					c5Stage = 0
					time.Sleep(200 * time.Millisecond)
				}
				if !c {
					c5Stage = 0
				}
			}
		} else {
			c5Stage = 0
		}

		// Alt+C+Y
		if alt {
			switch yStage {
			case 0:
				if c {
					yStage = 1
				}
			case 1:
				if y {
					counter.UndoLast()
					yStage = 0
					time.Sleep(200 * time.Millisecond)
				}
				if !c {
					yStage = 0
				}
			}
		} else {
			yStage = 0
		}

		time.Sleep(50 * time.Millisecond)
	}
}
