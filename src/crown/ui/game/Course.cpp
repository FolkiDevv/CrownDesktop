#include "Course.h"

#include <algorithm>
#include <cmath>
#include <numbers>

namespace Crown::Ui::Runner {
    using enum Kind;
    constexpr double tau = 2 * std::numbers::pi;

    Album::Album(const QList<int> &saved) {
        for (int id : saved)
            if (id >= 0 && id < PlaceCount && !visits.contains(id)) visits.append(id);
        for (int id = 0; id < PlaceCount; ++id)
            if (!visits.contains(id)) remaining.append(id);
    }

    int Album::next(QRandomGenerator &random) {
        if (remaining.isEmpty()) {
            for (int i = 0; i < PlaceCount; ++i) remaining.append(i);
        }
        int index = random.bounded(int(remaining.size()));
        if (remaining[index] == last && remaining.size() > 1) index = (index + 1) % remaining.size();
        return remaining[index]; // A restart while still entering the frame must not lose a place.
    }

    void Album::visit(int id) {
        remaining.removeOne(id);
        last = id;
        if (!visits.contains(id)) visits.append(id);
    }

    Course::Course(bool snow, quint32 value) : winter(snow), random(value) {
        seed = roll() * tau;
        next = winter ? 332 : 1.5 + roll() * .85;
        powerUp = winter ? 1750 + roll() * 680 : 8 + roll() * 6;
        nextView = 15 + roll() * 15;
        if (winter) {
            speed = 103;
            pitch = std::atan(slope(0));
            for (int i = 0; i < 6; ++i) items.append(Item{Gem, 62. + i * 24, 12});
        } else {
            items.append(Item{Gem, .36, 25});
            press();
        }
    }

    double Course::pace(double seconds) {
        return 83 * (1 + 3 * std::min(seconds / 90, 1.));
    }

    void Course::advance(double seconds, int width, Album &album) {
        while (seconds > 0 && !over) {
            const double dt = std::min(seconds, .01);
            seconds -= dt;
            time += dt;
            if (time >= until) notice = Notice::None;
            grace = std::max(0., grace - dt);
            const double before = distance;
            if (winter) {
                stepSnow(dt, width);
                fillSnow(width);
            } else {
                stepRun(dt);
                fillRun(width);
            }
            for (auto &view : views) {
                view.x -= (distance - before) * (winter ? .22 : .62);
                if (!view.seen && view.x <= width - 60) {
                    album.visit(view.id);
                    view.seen = true;
                }
            }
            views.removeIf([](const View &view) { return view.x < -92; });
            bursts.removeIf([this](const Burst &b) { return time - b.at > .36; });
            const double gap = std::abs(std::remainder(width + 56 + distance * .22 - 266, 650.));
            if (time >= nextView && (!winter || gap >= 96)) {
                views.append(View{album.next(random), width + (winter ? 24. : 0.)});
                nextView = time + 15 + roll() * 15;
            }
        }
    }

    void Course::tell(Notice message, double duration) {
        notice = message;
        until = time + duration;
    }

    void Course::press() {
        if (over) return;
        if (winter) {
            held = true;
            if (!airborne)
                jump();
            else if (velocity < 0 && height < 10)
                buffer = .13;
        } else {
            if (height == 0) {
                velocity = 99;
                height = .01;
                doubleJump = true;
                glide = 0;
            } else if (doubleJump) {
                velocity = std::sqrt(308 * std::max(0., 18 - height));
                doubleJump = false;
                glide = .13;
            } else
                return;
            sounds.append(Sound::Jump);
        }
    }

    void Course::crash(Notice reason) {
        pending = pendingFlips = streak = 0;
        boost = grind = 0;
        if (grace > 0) return;
        if (shield) {
            sounds.append(Sound::ShieldBreak);
            shield = false;
            grace = winter ? .78 : .55;
            tell(Notice::LostShield);
        } else {
            tell(reason);
            over = true;
            sounds.append(Sound::Hit);
        }
    }

    void Course::collect(Item &item) {
        const bool bonus = item.kind == Shield;
        if (bonus) {
            shield = true;
            tell(Notice::Protected);
        }
        sounds.append(bonus ? Sound::ShieldPickup : Sound::Gem);
        score += bonus ? 3 : 2;
        item.broken = true;
    }

    void Course::fillRun(int width) {
        while (next < time + width / speed + .5) {
            constexpr Kind options[]{Spike, Crate, Bat, Cache, Wide};
            Kind kind;
            do {
                kind = options[random.bounded(wave ? 5 : 4)];
            } while (kind == previous);
            const double trail = roll();
            auto coin = [&](double x, double y) { items.append(Item{Gem, next + x, y}); };
            if (kind != Cache) items.append(Item{kind, next, kind == Bat ? 27. : 0.});
            if (kind == Bat) {
                int n = trail < .5 ? 3 : 4;
                for (int i = 0; i < n; ++i) coin((i - (n - 1) * .5) * .28, 6);
            } else if (kind == Wide) {
                if (trail < .5) {
                    coin(-.34, 21);
                    coin(0, 29);
                    coin(.34, 24);
                } else {
                    coin(-.39, 17);
                    coin(-.13, 26);
                    coin(.13, 29);
                    coin(.39, 22);
                }
            } else if (kind == Cache) {
                if (trail < .33) {
                    coin(-.35, 6);
                    coin(0, 7);
                    coin(.35, 6);
                } else if (trail < .66) {
                    coin(-.44, 6);
                    coin(-.15, 21);
                    coin(.15, 26);
                    coin(.44, 9);
                } else {
                    coin(-.4, 15);
                    coin(-.12, 28);
                    coin(.16, 28);
                    coin(.44, 17);
                }
            } else if (trail < .5) {
                coin(-.22, 17);
                coin(.11, 26);
            } else {
                coin(-.29, 16);
                coin(0, 28);
                coin(.29, 16);
            }
            const bool bonus = next >= powerUp;
            if (bonus) {
                items.append(Item{Shield, next + .7, 11});
                powerUp = next + 22 + roll() * 14;
            }
            ++wave;
            previous = kind;
            next += std::max(kind == Wide ? 1.53 : bonus ? 1.4 : 1.06, (1.8 + roll() * .9) * 83 / pace(next));
        }
    }

    void Course::stepRun(double dt) {
        speed = pace(time);
        distance += speed * dt;
        if (height > 0) {
            if (glide > 0 && velocity <= 0)
                glide = std::max(0., glide - dt);
            else {
                const double gravity = doubleJump ? 280 : 154;
                height = std::max(0., height + velocity * dt - gravity * dt * dt / 2);
                velocity -= gravity * dt;
            }
        }
        for (auto &item : items) {
            const double dx = offset(item);
            if (item.kind == Gem || item.kind == Shield) {
                if (std::abs(dx) < 10 && item.y > height - 1 && item.y < height + 20) collect(item);
            } else if (!item.passed) {
                const int reach = item.kind == Wide ? radius() + 5 : 11;
                if (dx < -reach) {
                    ++score;
                    item.passed = true;
                } else if (dx < reach && !grace && (item.kind == Bat ? height > 5 : height < (item.kind == Crate ? 9 : 5))) {
                    crash(Notice::Collision);
                    if (over) return;
                    item.broken = true;
                }
            }
        }
        items.removeIf([this](const Item &o) { return o.broken || offset(o) < -23 - radius(); });
    }

    // Cubic Hermite sections meet at a common slope, including at the boundary of each 1120 px hill.
    double Course::noise(int index) const {
        const double n = std::sin(index * 78.233 + seed) * 43758.5453;
        return n - std::floor(n);
    }

    double Course::ground(double x) const {
        const int section = int(std::floor(x / 1120)), i = section * 7;
        const double u = x - section * 1120., bottom = 135 + noise(i) * 35;
        struct Key {
            double x, y, m;
        };
        const Key keys[]{{0, 0, .14},
                         {254 + noise(i + 1) * 66, bottom, .04},
                         {424 + noise(i + 2) * 46, bottom - 22 - noise(i + 3) * 17, -.05},
                         {700 + noise(i + 4) * 58, 252 + noise(i + 5) * 36, .52},
                         {920, 318 + noise(i + 6) * 19, -.06},
                         {1120, 316, .14}};
        int j = 1;
        while (j < 5 && keys[j].x < u) ++j;
        const auto &a = keys[j - 1], &b = keys[j];
        const double len = b.x - a.x, t = (u - a.x) / len;
        return section * 316. + a.y + (b.y - a.y) * t * t * (3 - 2 * t) + len * t * (1 - t) * (a.m * (1 - t) - b.m * t);
    }

    double Course::slope(double x) const {
        return (ground(x + 2) - ground(x - 2)) / 4;
    }

    double Course::cable(const Item &o, double x) const {
        const int spans = int(std::ceil(o.length / 125));
        const double u = std::clamp((x - o.x) / o.length, 0., 1.) * spans;
        const int i = std::min(spans - 1, int(u));
        const double t = u - i, a = o.x + o.length * i / spans, b = o.x + o.length * (i + 1) / spans;
        return ground(a) * (1 - t) + ground(b) * t - 31 + 20 * t * (1 - t);
    }

    double Course::grade() const {
        return rail ? (cable(*rail, distance + 1) - cable(*rail, distance - 1)) / 2 : slope(distance);
    }

    void Course::fillSnow(int width) {
        while (next < distance + width / lens + 250) {
            const double chance = roll();
            const Kind kind = wave == 0                          ? Rock
                              : wave == 1                        ? Rail
                              : wave == 2                        ? Ramp
                              : chance < .18                     ? Cache
                              : chance < .40 && previous != Rail ? Rail
                              : chance < .57                     ? Log
                              : chance < .81                     ? Rock
                                                                 : Ramp;
            const double p = std::max(150., pace(time + (next - distance) / speed));
            const double length = kind == Rail ? std::max(190., p * 1.52) : 0;
            Item object{kind, next, 0, length};
            if (kind != Cache) items.append(object);
            const int count = kind == Rail ? 7 : kind == Cache ? 6 : 5;
            for (int i = 0; i < count; ++i) {
                const double j = i - (count - 1) * .5;
                const double x = next + (kind == Rail ? length * i / (count - 1) : p * (j * .145 + (kind == Ramp ? .59 : 0)));
                const bool bonus = x >= powerUp && i == count / 2;
                const double y = kind == Cache  ? 11
                                 : kind == Rail ? ground(x) - cable(object, x) + 10
                                                : (kind == Ramp ? 76 : 37) - 5 * j * j;
                items.append(Item{bonus ? Shield : Gem, x, y});
                if (bonus) powerUp = x + p * (13 + roll() * 9);
            }
            next += length;
            if (kind == Rail && (wave == 1 || chance < .29)) {
                Item second{Rail, next + p * .46, 0, std::max(146., p * 1.16)};
                items.append(second);
                for (int i = 1; i <= 4; ++i) {
                    const double x = second.x + second.length * i / 5;
                    items.append(Item{Gem, x, ground(x) - cable(second, x) + 10});
                }
                next = second.x + second.length + p * 1.72;
                items.append(Item{Rock, next});
            }
            previous = kind;
            next += p * ((kind == Ramp ? 2.35 : kind == Rail ? 2.12 : 1.88) + roll() * .58);
            ++wave;
        }
    }

    void Course::jump(bool ramp) {
        const double drop = ground(distance + speed * .91) - ground(distance);
        velocity = (ramp ? 203 : rail ? 158 : 144) - std::clamp(.23 * speed * grade() + .77 * drop / .91, -40., 115.);
        // Keep the first part of the arc clear of uphill lips at high speed.
        for (double t : {.22, .44, .68}) {
            const double rise = ground(distance) - ground(distance + speed * t);
            const double clearance = 100 * t * (.81 - t) / (.81 * .81);
            velocity = std::max(velocity, (rise + clearance - height) / t + 152 * t);
        }
        airborne = true;
        air = .001;
        height += .01;
        rotation = spin = buffer = 0;
        rail.reset();
        sounds.append(Sound::Jump);
    }

    void Course::land(std::optional<Item> onRail, bool bounce) {
        const int turns = qRound(rotation / tau);
        const bool missed = std::abs(rotation - turns * tau) > 1.24;
        airborne = false;
        rotation = spin = velocity = 0;
        rail = onRail;
        height = rail ? ground(distance) - cable(*rail, distance) : 0;
        landing = .23;
        if (missed) {
            crash(Notice::BadLanding);
            return;
        }
        pendingFlips += turns;
        pending += turns * 3;
        streak += turns;
        if (rail || bounce) {
            pending += rail ? 4 : 3;
            ++streak;
            grind = 0;
            sounds.append(Sound::Gem);
            if (bounce) {
                height = 12;
                jump();
                return;
            }
        } else if (pending) {
            // Only touching snow banks a chain, including transfers between cables.
            flips += pendingFlips;
            reward = pending * streak;
            score += reward;
            boost = boostDuration = std::min(2.6, 1.16 + .42 * streak);
            speed = std::min(332., speed + 18 + streak * 6);
            tell(Notice::Combo, .85);
            pending = pendingFlips = streak = 0;
            grind = 0;
            sounds.append(Sound::Gem);
        }
        if (buffer > 0) jump();
    }

    void Course::stepSnow(double dt, int width) {
        buffer = std::max(0., buffer - dt);
        boost = std::max(0., boost - dt);
        landing = std::max(0., landing - dt);
        double incline = grade();
        const double force = airborne ? 0 : 157 * incline / std::sqrt(1 + incline * incline);
        const double drag = (speed - (pace(time) * .82 + 29)) * (airborne ? .12 : .64);
        speed = std::clamp(speed + (force - drag + (boost > 0 ? 32 : 0)) * dt, 86., 332.);
        const double delta = speed * dt, before = ground(distance);
        distance += delta;
        const double here = ground(distance);
        if (rail) {
            if (streak) grind += delta;
            if (grind >= 54) {
                ++pending;
                grind -= 54;
            }
            height = here - cable(*rail, distance);
            if (distance >= rail->x + rail->length) {
                rail.reset();
                airborne = true;
                air = .001;
                velocity = 52 - speed * incline;
            }
        }
        if (airborne) {
            air += dt;
            const double prior = height;
            height += here - before + velocity * dt - 152 * dt * dt;
            velocity -= 304 * dt;
            const double target = held && air > .115 ? tau / .71 : 0;
            spin += (target - spin) * (1 - std::exp(-dt * (held ? 15 : 24)));
            rotation += spin * dt;
            if (!held) {
                const double error = std::round(rotation / tau) * tau - rotation;
                if (std::abs(error) < 1.07) rotation += error * (1 - std::exp(-dt * 12));
            }
            for (const auto &o : items) {
                if (o.kind == Rail && distance >= o.x && distance <= o.x + o.length &&
                    prior >= before - cable(o, distance - delta) && height <= here - cable(o, distance)) {
                    land(o);
                    break;
                }
            }
            if (airborne && prior >= 12 && height < 12 && !boost) {
                for (auto &o : items) {
                    if (o.kind == Rock && !o.passed && std::abs(offset(o)) <= 9) {
                        o.passed = true;
                        land({}, true);
                        break;
                    }
                }
            }
            if (height <= 0 && airborne) land();
            if (over) return;
        }
        if (rail)
            incline = grade();
        else if (!airborne) {
            for (auto &o : items) {
                if (o.kind != Ramp || o.passed || offset(o) >= 24) continue;
                const double progress = std::clamp(1 - offset(o) / 24, 0., 1.);
                height = 11 * progress * progress;
                incline -= 22 * progress / 24;
                if (distance >= o.x) {
                    o.passed = true;
                    jump(true);
                    tell(Notice::Ramp, .55);
                }
                break;
            }
        }
        const double angle = airborne ? std::atan2(-velocity, speed) * .68 : std::atan(incline);
        pitch += (angle - pitch) * (1 - std::exp(-dt * (airborne ? 5 : 18)));
        const double scale = std::clamp(width / (305 + .81 * speed), .5, .89) * (1 - std::min(.18, height * .0016));
        lens += (scale - lens) * (1 - std::exp(-dt * 2.7));
        const double aim = here + .29 * (ground(distance + 145) - here) - .32 * height;
        camera += (aim - camera) * (1 - std::exp(-dt * 7));

        for (auto &o : items) {
            const double dx = offset(o);
            if (dx > 15 || o.kind == Rail || o.passed) continue;
            if (o.kind == Shield || o.kind == Gem) {
                const double y = o.y + here - ground(o.x);
                if (std::abs(dx) < 14 && y > height - 4 && y < height + 26) collect(o);
            } else if (o.kind == Ramp) {
                if (dx <= 0) o.passed = true;
            } else if (dx < -12) {
                ++score;
                o.passed = true;
            } else if (dx < 11 && height < (o.kind == Rock ? 10 : 7) && !grace) {
                o.passed = true;
                if (boost > 0) {
                    o.broken = true;
                    score += 3;
                    sounds.append(Sound::Gem);
                    tell(Notice::Smash, .65);
                } else
                    crash(Notice::Collision);
                if (over) return;
            }
        }
        items.removeIf([this](const Item &o) { return o.broken || offset(o) + o.length < -240; });
    }
}
