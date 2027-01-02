// Package game runs the Home runner independently of the connection controller.
// Coordinates are in half-size scene pixels. On foot item X is an arrival time,
// while on skis it is a position on the continuous downhill course.
package game

import (
	"math"
	"math/rand/v2"
	"slices"
	"time"
)

const placeCount = 122
const tau = 2 * math.Pi

type kind int

const (
	gem kind = iota
	shield
	spike
	wide
	crate
	bat
	cache
	rail
	rock
	logObstacle
	ramp
)

type sound int

const (
	jump sound = iota
	coin
	pickup
	shieldBreak
	hit
)

type item struct {
	Kind           kind
	X, Y, Length   float64
	passed, broken bool
}
type view struct {
	ID   int
	X    float64
	Seen bool
}
type album struct {
	Visits    []int
	remaining []int
	last      int
}

func season(date time.Time) (winter, holiday bool) {
	d := int(date.Month())*100 + date.Day()
	return d >= 1201 || d < 301, d >= 1215 || d <= 107
}

func newAlbum(saved []int) album {
	a := album{last: -1}
	for id := range placeCount {
		a.remaining = append(a.remaining, id)
	}
	for _, id := range saved {
		if id >= 0 && id < placeCount {
			a.visit(id)
		}
	}
	a.last = -1
	return a
}
func (a *album) next(r *rand.Rand) int {
	if len(a.remaining) == 0 {
		for id := range placeCount {
			a.remaining = append(a.remaining, id)
		}
	}
	i := r.IntN(len(a.remaining))
	if a.remaining[i] == a.last {
		i = (i + 1) % len(a.remaining)
	}
	return a.remaining[i]
}
func (a *album) visit(id int) {
	a.last = id
	if i := slices.Index(a.remaining, id); i >= 0 {
		a.remaining = slices.Delete(a.remaining, i, i+1)
	}
	if !slices.Contains(a.Visits, id) {
		a.Visits = append(a.Visits, id)
	}
}

type course struct {
	Over, Shield, Airborne                         bool
	Time, Distance, Height, Speed, Pitch, Rotation float64
	Camera, Lens, Landing, Boost, BoostDuration    float64
	Score, Flips, Streak, Pending, Reward          int
	Notice                                         string
	Rail                                           *item
	Items                                          []item
	Views                                          []view
	Sounds                                         []sound
	Seed                                           float64

	winter                                                  bool
	random                                                  *rand.Rand
	next, powerUp, nextView                                 float64
	wave, pendingFlips                                      int
	previous                                                kind
	velocity, glide, grace, buffer, air, spin, grind, until float64
	held, doubleJump                                        bool
}

func choose[T any](ok bool, a, b T) T {
	if ok {
		return a
	}
	return b
}
func clamp(v, lo, hi float64) float64 { return min(hi, max(lo, v)) }
func (c *course) roll() float64       { return c.random.Float64() }
func newCourse(winter bool, seed uint64) *course {
	c := &course{winter: winter, random: rand.New(rand.NewPCG(seed, 0)), Speed: 83, Camera: 18, Lens: .8, BoostDuration: 1}
	c.Seed = c.roll() * tau
	if winter {
		c.next = 332
		c.powerUp = 1750 + c.roll()*680
		c.Speed = 103
		c.Pitch = math.Atan(c.slope(0))
		for i := range 6 {
			c.add(gem, float64(62+i*24), 12)
		}
	} else {
		c.next = 1.5 + c.roll()*.85
		c.powerUp = 8 + c.roll()*6
		c.add(gem, .36, 25)
		c.press()
	}
	c.nextView = 15 + c.roll()*15
	return c
}

func (c *course) add(k kind, x, y float64) { c.Items = append(c.Items, item{Kind: k, X: x, Y: y}) }
func pace(seconds float64) float64         { return 83 * (1 + 3*min(seconds/90, 1)) }
func (c *course) offset(o item) float64 {
	if c.winter {
		return o.X - c.Distance
	}
	return (o.X - c.Time) * c.Speed
}
func (c *course) advance(seconds, width float64, a *album) {
	for seconds > 0 && !c.Over {
		dt := min(seconds, .01)
		seconds -= dt
		c.Time += dt
		if c.Time >= c.until {
			c.Notice = ""
		}
		c.grace = max(0, c.grace-dt)
		before := c.Distance
		if c.winter {
			c.stepSnow(dt, width)
			c.fillSnow(width)
		} else {
			c.stepRun(dt)
			c.fillRun(width)
		}
		for i := range c.Views {
			v := &c.Views[i]
			v.X -= (c.Distance - before) * choose(c.winter, .22, .62)
			if !v.Seen && v.X <= width-60 {
				a.visit(v.ID)
				v.Seen = true
			}
		}
		c.Views = slices.DeleteFunc(c.Views, func(v view) bool { return v.X < -92 })
		gap := math.Abs(math.Remainder(width+56+c.Distance*.22-266, 650))
		if c.Time >= c.nextView && (!c.winter || gap >= 96) {
			c.Views = append(c.Views, view{ID: a.next(c.random), X: width + choose(c.winter, 24., 0.)})
			c.nextView = c.Time + 15 + c.roll()*15
		}
	}
}

func (c *course) tell(message string, duration float64) {
	c.Notice = message
	c.until = c.Time + duration
}
func (c *course) press() {
	if c.Over {
		return
	}
	if c.winter {
		c.held = true
		if !c.Airborne {
			c.jump(false)
		} else if c.velocity < 0 && c.Height < 10 {
			c.buffer = .13
		}
		return
	}
	if c.Height == 0 {
		c.velocity, c.Height, c.doubleJump, c.glide = 99, .01, true, 0
	} else if c.doubleJump {
		c.velocity = math.Sqrt(308 * max(0, 18-c.Height))
		c.doubleJump, c.glide = false, .13
	} else {
		return
	}
	c.Sounds = append(c.Sounds, jump)
}
func (c *course) crash(reason string) {
	c.Pending, c.pendingFlips, c.Streak, c.Boost, c.grind = 0, 0, 0, 0, 0
	if c.grace > 0 {
		return
	}
	if c.Shield {
		c.Sounds = append(c.Sounds, shieldBreak)
		c.Shield = false
		c.grace = choose(c.winter, .78, .55)
		c.tell("lost", 1.15)
	} else {
		c.tell(reason, 1.15)
		c.Over = true
		c.Sounds = append(c.Sounds, hit)
	}
}
func (c *course) collect(o *item) {
	bonus := o.Kind == shield
	if bonus {
		c.Shield = true
		c.tell("protected", 1.15)
	}
	c.Sounds = append(c.Sounds, choose(bonus, pickup, coin))
	c.Score += choose(bonus, 3, 2)
	o.broken = true
}

func (c *course) fillRun(width float64) {
	for c.next < c.Time+width/c.Speed+.5 {
		options := [...]kind{spike, crate, bat, cache, wide}
		k := c.previous
		for k == c.previous {
			k = options[c.random.IntN(choose(c.wave == 0, 4, 5))]
		}
		trail := c.roll()
		coins := func(xy ...float64) {
			for i := 0; i < len(xy); i += 2 {
				c.add(gem, c.next+xy[i], xy[i+1])
			}
		}
		if k != cache {
			c.add(k, c.next, choose(k == bat, 27., 0.))
		}
		switch k {
		case bat:
			n := choose(trail < .5, 3, 4)
			for i := range n {
				coins((float64(i)-float64(n-1)*.5)*.28, 6)
			}
		case wide:
			if trail < .5 {
				coins(-.34, 21, 0, 29, .34, 24)
			} else {
				coins(-.39, 17, -.13, 26, .13, 29, .39, 22)
			}
		case cache:
			if trail < .33 {
				coins(-.35, 6, 0, 7, .35, 6)
			} else if trail < .66 {
				coins(-.44, 6, -.15, 21, .15, 26, .44, 9)
			} else {
				coins(-.4, 15, -.12, 28, .16, 28, .44, 17)
			}
		default:
			if trail < .5 {
				coins(-.22, 17, .11, 26)
			} else {
				coins(-.29, 16, 0, 28, .29, 16)
			}
		}
		bonus := c.next >= c.powerUp
		if bonus {
			c.add(shield, c.next+.7, 11)
			c.powerUp = c.next + 22 + c.roll()*14
		}
		c.wave++
		c.previous = k
		c.next += max(choose(k == wide, 1.53, choose(bonus, 1.4, 1.06)), (1.8+c.roll()*.9)*83/pace(c.next))
	}
}

func (c *course) stepRun(dt float64) {
	c.Speed = pace(c.Time)
	c.Distance += c.Speed * dt
	if c.Height > 0 {
		if c.glide > 0 && c.velocity <= 0 {
			c.glide = max(0, c.glide-dt)
		} else {
			gravity := choose(c.doubleJump, 280., 154.)
			c.Height = max(0, c.Height+c.velocity*dt-gravity*dt*dt/2)
			c.velocity -= gravity * dt
		}
	}
	radius := math.Round(c.Speed * .28)
	for i := range c.Items {
		o := &c.Items[i]
		dx := c.offset(*o)
		if o.Kind == gem || o.Kind == shield {
			if math.Abs(dx) < 10 && o.Y > c.Height-1 && o.Y < c.Height+20 {
				c.collect(o)
			}
		} else if !o.passed {
			reach := choose(o.Kind == wide, radius+5, 11.)
			if dx < -reach {
				c.Score++
				o.passed = true
			} else if dx < reach && c.grace == 0 && choose(o.Kind == bat, c.Height > 5, c.Height < choose(o.Kind == crate, 9., 5.)) {
				c.crash("collision")
				if c.Over {
					break
				}
				o.broken = true
			}
		}
	}
	c.Items = slices.DeleteFunc(c.Items, func(o item) bool { return o.broken || c.offset(o) < -23-radius })
}
