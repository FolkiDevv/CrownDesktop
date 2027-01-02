package game

import (
	"math"
	"slices"
)

func (c *course) noise(index int) float64 {
	n := math.Sin(float64(index)*78.233+c.Seed) * 43758.5453
	return n - math.Floor(n)
}

// Adjacent Hermite sections have matching derivatives, including at the
// boundary of each 1120px hill. The renderer gets these same control points.
type key struct{ X, Y, M float64 }

func (c *course) hill(section int) [6]key {
	i := section * 7
	bottom := 135 + c.noise(i)*35
	return [6]key{{0, 0, .14}, {254 + c.noise(i+1)*66, bottom, .04},
		{424 + c.noise(i+2)*46, bottom - 22 - c.noise(i+3)*17, -.05},
		{700 + c.noise(i+4)*58, 252 + c.noise(i+5)*36, .52},
		{920, 318 + c.noise(i+6)*19, -.06}, {1120, 316, .14}}
}
func (c *course) ground(x float64) float64 {
	section := math.Floor(x / 1120)
	u := x - section*1120
	keys := c.hill(int(section))
	j := 1
	for j < 5 && keys[j].X < u {
		j++
	}
	a, b := keys[j-1], keys[j]
	length := b.X - a.X
	t := (u - a.X) / length
	return section*316 + a.Y + (b.Y-a.Y)*t*t*(3-2*t) + length*t*(1-t)*(a.M*(1-t)-b.M*t)
}
func (c *course) slope(x float64) float64 { return (c.ground(x+2) - c.ground(x-2)) / 4 }
func (c *course) cable(o item, x float64) float64 {
	spans := math.Ceil(o.Length / 125)
	u := clamp((x-o.X)/o.Length, 0, 1) * spans
	i := min(spans-1, math.Floor(u))
	t, a, b := u-i, o.X+o.Length*i/spans, o.X+o.Length*(i+1)/spans
	return c.ground(a)*(1-t) + c.ground(b)*t - 31 + 20*t*(1-t)
}
func (c *course) grade() float64 {
	if c.Rail != nil {
		return (c.cable(*c.Rail, c.Distance+1) - c.cable(*c.Rail, c.Distance-1)) / 2
	}
	return c.slope(c.Distance)
}
func (c *course) fillSnow(width float64) {
	for c.next < c.Distance+width/c.Lens+250 {
		chance := c.roll()
		var k kind
		switch {
		case c.wave == 0:
			k = rock
		case c.wave == 1:
			k = rail
		case c.wave == 2:
			k = ramp
		case chance < .18:
			k = cache
		case chance < .40 && c.previous != rail:
			k = rail
		case chance < .57:
			k = logObstacle
		case chance < .81:
			k = rock
		default:
			k = ramp
		}
		p := max(150, pace(c.Time+(c.next-c.Distance)/c.Speed))
		length := choose(k == rail, max(190, p*1.52), 0.)
		object := item{Kind: k, X: c.next, Length: length}
		if k != cache {
			c.Items = append(c.Items, object)
		}
		count := choose(k == rail, 7, choose(k == cache, 6, 5))
		for i := range count {
			j := float64(i) - float64(count-1)*.5
			x := c.next + choose(k == rail, length*float64(i)/float64(count-1), p*(j*.145+choose(k == ramp, .59, 0.)))
			bonus := x >= c.powerUp && i == count/2
			y := choose(k == ramp, 76., 37.) - 5*j*j
			if k == cache {
				y = 11
			} else if k == rail {
				y = c.ground(x) - c.cable(object, x) + 10
			}
			c.add(choose(bonus, shield, gem), x, y)
			if bonus {
				c.powerUp = x + p*(13+c.roll()*9)
			}
		}
		c.next += length
		if k == rail && (c.wave == 1 || chance < .29) {
			second := item{Kind: rail, X: c.next + p*.46, Length: max(146, p*1.16)}
			c.Items = append(c.Items, second)
			for i := 1; i <= 4; i++ {
				x := second.X + second.Length*float64(i)/5
				c.add(gem, x, c.ground(x)-c.cable(second, x)+10)
			}
			c.next = second.X + second.Length + p*1.72
			c.add(rock, c.next, 0)
		}
		c.previous = k
		c.next += p * (choose(k == ramp, 2.35, choose(k == rail, 2.12, 1.88)) + c.roll()*.58)
		c.wave++
	}
}

func (c *course) jump(fromRamp bool) {
	drop := c.ground(c.Distance+c.Speed*.91) - c.ground(c.Distance)
	c.velocity = choose(fromRamp, 203., choose(c.Rail != nil, 158., 144.)) - clamp(.23*c.Speed*c.grade()+.77*drop/.91, -40, 115)
	for _, t := range []float64{.22, .44, .68} {
		rise := c.ground(c.Distance) - c.ground(c.Distance+c.Speed*t)
		clearance := 100 * t * (.81 - t) / (.81 * .81)
		c.velocity = max(c.velocity, (rise+clearance-c.Height)/t+152*t)
	}
	c.Airborne = true
	c.air = .001
	c.Height += .01
	c.Rotation, c.spin, c.buffer = 0, 0, 0
	c.Rail = nil
	c.Sounds = append(c.Sounds, jump)
}
func (c *course) land(onRail *item, bounce bool) {
	turns := int(math.Round(c.Rotation / tau))
	missed := math.Abs(c.Rotation-float64(turns)*tau) > 1.24
	c.Airborne = false
	c.Rotation, c.spin, c.velocity = 0, 0, 0
	c.Rail = onRail
	c.Height = 0
	if onRail != nil {
		c.Height = c.ground(c.Distance) - c.cable(*onRail, c.Distance)
	}
	c.Landing = .23
	if missed {
		c.crash("landing")
		return
	}
	c.pendingFlips += turns
	c.Pending += turns * 3
	c.Streak += turns
	if onRail != nil || bounce {
		c.Pending += choose(onRail != nil, 4, 3)
		c.Streak++
		c.grind = 0
		c.Sounds = append(c.Sounds, coin)
		if bounce {
			c.Height = 12
			c.jump(false)
			return
		}
	} else if c.Pending > 0 {
		// A chain is banked only when the skier touches snow.
		c.Flips += c.pendingFlips
		c.Reward = c.Pending * c.Streak
		c.Score += c.Reward
		c.BoostDuration = min(2.6, 1.16+.42*float64(c.Streak))
		c.Boost = c.BoostDuration
		c.Speed = min(332, c.Speed+18+float64(c.Streak)*6)
		c.tell("combo", .85)
		c.Pending, c.pendingFlips, c.Streak, c.grind = 0, 0, 0, 0
		c.Sounds = append(c.Sounds, coin)
	}
	if c.buffer > 0 {
		c.jump(false)
	}
}

func (c *course) stepSnow(dt, width float64) {
	c.buffer = max(0, c.buffer-dt)
	c.Boost = max(0, c.Boost-dt)
	c.Landing = max(0, c.Landing-dt)
	incline := c.grade()
	force := choose(c.Airborne, 0., 157*incline/math.Sqrt(1+incline*incline))
	drag := (c.Speed - (pace(c.Time)*.82 + 29)) * choose(c.Airborne, .12, .64)
	c.Speed = clamp(c.Speed+(force-drag+choose(c.Boost > 0, 32., 0.))*dt, 86, 332)
	delta, before := c.Speed*dt, c.ground(c.Distance)
	c.Distance += delta
	here := c.ground(c.Distance)
	if r := c.Rail; r != nil {
		if c.Streak > 0 {
			c.grind += delta
		}
		if c.grind >= 54 {
			c.Pending++
			c.grind -= 54
		}
		c.Height = here - c.cable(*r, c.Distance)
		if c.Distance >= r.X+r.Length {
			c.Rail = nil
			c.Airborne = true
			c.air = .001
			c.velocity = 52 - c.Speed*incline
		}
	}
	if c.Airborne {
		c.flight(dt, delta, before, here)
		if c.Over {
			return
		}
	}
	if c.Rail != nil {
		incline = c.grade()
	} else if !c.Airborne {
		for i := range c.Items {
			o := &c.Items[i]
			if o.Kind != ramp || o.passed || c.offset(*o) >= 24 {
				continue
			}
			progress := clamp(1-c.offset(*o)/24, 0, 1)
			c.Height = 11 * progress * progress
			incline -= 22 * progress / 24
			if c.Distance >= o.X {
				o.passed = true
				c.jump(true)
				c.tell("ramp", .55)
			}
			break
		}
	}
	angle := choose(c.Airborne, math.Atan2(-c.velocity, c.Speed)*.68, math.Atan(incline))
	c.Pitch += (angle - c.Pitch) * (1 - math.Exp(-dt*choose(c.Airborne, 5., 18.)))
	scale := clamp(width/(305+.81*c.Speed), .5, .89) * (1 - min(.18, c.Height*.0016))
	c.Lens += (scale - c.Lens) * (1 - math.Exp(-dt*2.7))
	aim := here + .29*(c.ground(c.Distance+145)-here) - .32*c.Height
	c.Camera += (aim - c.Camera) * (1 - math.Exp(-dt*7))

	for i := range c.Items {
		o := &c.Items[i]
		dx := c.offset(*o)
		if dx > 15 || o.Kind == rail || o.passed {
			continue
		}
		if o.Kind == shield || o.Kind == gem {
			y := o.Y + here - c.ground(o.X)
			if math.Abs(dx) < 14 && y > c.Height-4 && y < c.Height+26 {
				c.collect(o)
			}
		} else if o.Kind == ramp {
			if dx <= 0 {
				o.passed = true
			}
		} else if dx < -12 {
			c.Score++
			o.passed = true
		} else if dx < 11 && c.Height < choose(o.Kind == rock, 10., 7.) && c.grace == 0 {
			o.passed = true
			if c.Boost > 0 {
				o.broken = true
				c.Score += 3
				c.Sounds = append(c.Sounds, coin)
				c.tell("smash", .65)
			} else {
				c.crash("collision")
			}
			if c.Over {
				break
			}
		}
	}
	c.Items = slices.DeleteFunc(c.Items, func(o item) bool { return o.broken || c.offset(o)+o.Length < -240 })
}

func (c *course) flight(dt, delta, before, here float64) {
	c.air += dt
	prior := c.Height
	c.Height += here - before + c.velocity*dt - 152*dt*dt
	c.velocity -= 304 * dt
	target := choose(c.held && c.air > .115, tau/.71, 0.)
	c.spin += (target - c.spin) * (1 - math.Exp(-dt*choose(c.held, 15., 24.)))
	c.Rotation += c.spin * dt
	if !c.held {
		err := math.Round(c.Rotation/tau)*tau - c.Rotation
		if math.Abs(err) < 1.07 {
			c.Rotation += err * (1 - math.Exp(-dt*12))
		}
	}
	for _, o := range c.Items {
		if o.Kind == rail && c.Distance >= o.X && c.Distance <= o.X+o.Length &&
			prior >= before-c.cable(o, c.Distance-delta) && c.Height <= here-c.cable(o, c.Distance) {
			c.land(&o, false)
			break
		}
	}
	if c.Airborne && prior >= 12 && c.Height < 12 && c.Boost == 0 {
		for i := range c.Items {
			o := &c.Items[i]
			if o.Kind == rock && !o.passed && math.Abs(c.offset(*o)) <= 9 {
				o.passed = true
				c.land(nil, true)
				break
			}
		}
	}
	if c.Height <= 0 && c.Airborne {
		c.land(nil, false)
	}
}
