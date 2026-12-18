#pragma once

#include <QDate>
#include <QRandomGenerator>
#include <QVector>
#include <optional>

namespace Crown::Ui::Runner {

    constexpr int PlaceCount = 122;
    inline bool snowSeason(QDate date) {
        return date.month() == 12 || date.month() <= 2;
    }
    inline bool holiday(QDate date) {
        const int day = date.month() * 100 + date.day();
        return day >= 1215 || day <= 107;
    }

    enum class Kind { Gem, Shield, Spike, Wide, Crate, Bat, Cache, Rail, Rock, Log, Ramp };
    enum class Sound { Jump, Gem, ShieldPickup, ShieldBreak, Hit };
    enum class Notice { None, Ramp, Combo, Smash, Collision, BadLanding, Protected, LostShield };

    struct Item {
        Kind kind;
        double x, y = 0, length = 0; // Time of arrival on foot, world X on skis. Y above the surface.
        bool passed = false, broken = false;
    };
    struct View {
        int id;
        double x;
        bool seen = false;
    };
    struct Burst {
        double at, height;
        bool shield;
    };

    class Album {
    public:
        explicit Album(const QList<int> &saved = {});
        QList<int> visits;
        int next(QRandomGenerator &random);
        void visit(int id);

    private:
        QList<int> remaining;
        int last = -1;
    };

    // One attempt. Inputs and the clock come from the widget. No wall time passes on pause.
    class Course {
    public:
        explicit Course(bool winter, quint32 seed);
        void press();
        void release() { held = false; }
        void advance(double seconds, int width, Album &album);
        static double pace(double seconds);
        double offset(const Item &item) const { return winter ? item.x - distance : (item.x - time) * speed; }
        int radius() const { return qRound(speed * .28); }
        double ground(double x) const;
        double slope(double x) const;
        double cable(const Item &rail, double x) const;
        double noise(int index) const;

        bool winter, over = false, shield = false, airborne = false;
        double time = 0, distance = 0, height = 0, speed = 83, pitch = 0, rotation = 0;
        double camera = 18, lens = .8, landing = 0, boost = 0, boostDuration = 1;
        int score = 0, flips = 0, streak = 0, pending = 0, reward = 0;
        Notice notice = Notice::None;
        std::optional<Item> rail;
        QVector<Item> items;
        QVector<View> views;
        QVector<Burst> bursts;
        QVector<Sound> sounds;

    private:
        QRandomGenerator random;
        double seed, next, powerUp, nextView;
        int wave = 0, pendingFlips = 0;
        std::optional<Kind> previous;
        double velocity = 0, glide = 0, grace = 0, buffer = 0, air = 0, spin = 0, grind = 0, until = 0;
        bool held = false, doubleJump = false;
        double roll() { return random.generateDouble(); }
        void tell(Notice message, double duration = 1.15);
        void fillRun(int width);
        void fillSnow(int width);
        void stepRun(double dt);
        void stepSnow(double dt, int width);
        void jump(bool ramp = false);
        void land(std::optional<Item> cable = {}, bool bounce = false);
        void crash(Notice reason);
        void collect(Item &item);
        double grade() const;
    };
}
