#include "../Audio.h"
#include "../Places.h"
#include "../Ranking.h"

#include <QFile>
#include <QSemaphore>
#include <QTest>
#include <cmath>

using namespace Crown::Ui::Runner;

class CourseTest : public QObject {
    Q_OBJECT
private slots:
    void ranking() {
        Ranking state;
        QVERIFY(state.begin(70).expired());
        state.setEnabled(true);
        const auto first = state.begin(12);
        QVERIFY(!first.expired());
        QVERIFY(state.begin(0).expired());
        QVERIFY(state.begin(23).expired());
        QVERIFY(state.begin(18).expired());
        QCOMPARE(state.complete(), 23);
        QVERIFY(!state.begin(23).expired());
        QVERIFY(state.begin(41).expired());
        state.setEnabled(false);
        QVERIFY(first.expired());
        QVERIFY(state.begin(100).expired());
        state.setEnabled(true);
        QVERIFY(first.expired());
        QVERIFY(!state.begin(0).expired());
        QCOMPARE(state.complete(), 0);
    }

    void nicknames() {
        QVERIFY(validNickname(QStringLiteral("Ёж")));
        QVERIFY(validNickname(QStringLiteral("Run_1234567890-я")));
        for (auto bad : {"", "a", "12345678901234567", "A B", "A!", "Aa\n", "<b>"}) QVERIFY(!validNickname(bad));
    }

    void samples() {
        QVERIFY(pitchSample({}, 1.).isEmpty());
        QVERIFY(pitchSample("abc", 1.).isEmpty());
        QVERIFY(pitchSample("ab", 1.667).isEmpty());
        QCOMPARE(pitchSample("aabbccdd", 1.5), QByteArray("aabb"));
        QFile gem(":/runner/gem.pcm");
        QVERIFY(gem.open(QIODevice::ReadOnly));
        const auto pcm = gem.readAll();
        QCOMPARE(pitchSample(pcm, 1.).size(), 72000);
        QCOMPARE(pitchSample(pcm, 1.667).size(), 43190);
    }
    void busyVoices() {
        QSemaphore gate;
        Voices voices;
        auto play = [&gate] { gate.tryAcquire(1, 5000); };
        for (int i = 0; i < 5; ++i) QVERIFY(voices.start(Sound::Gem, play));
        QVERIFY(!voices.start(Sound::Gem, play));
        for (auto sound : {Sound::Jump, Sound::ShieldBreak, Sound::Hit}) QVERIFY(voices.start(sound, play));
        QVERIFY(!voices.start(Sound::Jump, play));
        gate.release(8);
    }
    void calendar() {
        for (int month = 1; month <= 12; ++month) QCOMPARE(snowSeason(QDate(2028, month, 1)), month < 3 || month == 12);
        QVERIFY(snowSeason(QDate(2028, 2, 29)));
        QVERIFY(!holiday(QDate(2027, 12, 14)));
        QVERIFY(holiday(QDate(2027, 12, 15)));
        QVERIFY(holiday(QDate(2028, 1, 7)));
        QVERIFY(!holiday(QDate(2028, 1, 8)));
    }
    void itinerary() {
        Album book({-1, 0, 0, PlaceCount, 1});
        QCOMPARE(book.visits.size(), 2);
        QRandomGenerator random(1);
        for (int n = 2; n < PlaceCount; ++n) {
            const int id = book.next(random);
            QVERIFY(!book.visits.contains(id));
            book.visit(id);
        }
        QCOMPARE(book.visits.size(), PlaceCount);
        QVERIFY(book.next(random) != book.visits.last());
        for (int i = 0; i < PlaceCount; ++i) {
            for (bool ru : {true, false}) {
                auto p = place(i, ru, ru ? "ru_RU" : "en");
                QVERIFY(!p.name.isEmpty() && !p.country.isEmpty());
                QVERIFY(p.url.isValid());
                QCOMPARE(p.url.scheme(), "https");
                QVERIFY(p.url.host() == "ru.wikipedia.org" || p.url.host() == "en.wikipedia.org");
                QVERIFY(p.url.path().startsWith("/wiki/"));
            }
        }
        auto fallback = place(0, false, "user@host/ru");
        QVERIFY(fallback.englishFallback);
        QCOMPARE(fallback.url.toString(), "https://en.wikipedia.org/wiki/Eiffel_Tower");
    }
    void accelerationAndJump() {
        QCOMPARE(Course::pace(0), 83.);
        QCOMPARE(Course::pace(45), 207.5);
        QCOMPARE(Course::pace(90), 332.);
        QCOMPARE(Course::pace(180), 332.);
        Album book;
        Course game(false, 7);
        game.advance(.34, 320, book);
        QVERIFY(game.height > 16);
        QCOMPARE(game.score, 2);
        game.press();
        game.press();
        QCOMPARE(game.sounds.count(Sound::Jump), 2);
        game.advance(.5, 320, book);
        QVERIFY(game.height > 5);
        game.advance(.3, 320, book);
        QCOMPARE(game.height, 0.);
    }
    void shieldAndCrash() {
        Album book;
        Course game(false, 1);
        game.advance(.8, 320, book);
        game.items = {{Kind::Shield, game.time, 11}, {Kind::Crate, game.time}};
        game.advance(.01, 320, book);
        QVERIFY(!game.shield && !game.over);
        QCOMPARE(game.sounds.last(), Sound::ShieldBreak);
        game.advance(.65, 320, book);
        game.items = {{Kind::Spike, game.time}};
        game.advance(.01, 320, book);
        QVERIFY(game.over);
        const auto ended = game.time;
        game.advance(3, 320, book);
        QCOMPARE(game.time, ended);
    }
    void pickupOnFinalStep() {
        for (bool winter : {false, true}) {
            Album book;
            Course game(winter, 1);
            game.advance(.8, 320, book);
            const double x = winter ? game.distance : game.time;
            const int score = game.score;
            game.items = {{Kind::Gem, x, 10}, {winter ? Kind::Rock : Kind::Crate, x}};
            game.advance(.01, 320, book);
            QVERIFY(game.over);
            QCOMPARE(game.score, score + 2);
            for (const auto &item : game.items) QVERIFY(!item.broken);
        }
    }
    void snow() {
        Album book;
        Course game(true, 2);
        QVERIFY(std::abs(game.ground(1120) - 316) < .001);
        QVERIFY(std::abs(game.slope(1120) - .14) < .02);
        QVERIFY(game.ground(175) != Course(true, 3).ground(175));
        game.advance(.01, 320, book);
        game.items = {{Kind::Ramp, game.distance + 1}};
        game.advance(.02, 320, book);
        QVERIFY(game.airborne);
        game.press();
        game.advance(.8, 320, book);
        game.release();
        game.advance(.85, 320, book);
        QVERIFY(!game.over);
        QCOMPARE(game.flips, 1);
        QCOMPARE(game.score, 3);
        QVERIFY(game.boost > 0);
        game.items = {{Kind::Rock, game.distance + 2}};
        game.advance(.04, 320, book);
        QCOMPARE(game.score, 6);
    }
    void transfer() {
        Album book;
        Course game(true, 1);
        game.advance(.01, 320, book);
        game.items = {{Kind::Rail, 10, 0, 175}};
        game.press();
        game.release();
        game.advance(.9, 320, book);
        QVERIFY(game.rail.has_value());
        QCOMPARE(game.score, 0);
        QVERIFY(game.pending >= 4);
        game.press();
        game.release();
        QVERIFY(!game.rail && game.airborne);
        game.advance(1.7, 320, book);
        QVERIFY(game.boost > 0);
        QVERIFY(game.score >= 4);
    }
    void missedLanding() {
        Album book;
        Course game(true, 2);
        game.press();
        game.advance(.45, 320, book);
        game.release();
        game.advance(1, 320, book);
        QVERIFY(game.over);
        QCOMPARE(game.notice, Notice::BadLanding);
    }
    void longCourses() {
        for (bool snow : {false, true}) {
            Album book;
            Course game(snow, 17);
            for (int i = 0; i < 2000; ++i) {
                game.shield = true;
                game.advance(.05, 320, book);
                game.sounds.clear();
                QVERIFY(!game.over && game.speed <= 332);
                QVERIFY(game.items.size() < 100);
                if (game.time < 15) QVERIFY(book.visits.isEmpty());
            }
            QVERIFY(book.visits.size() >= 3);
        }
    }
};

QTEST_GUILESS_MAIN(CourseTest)
#include "CourseTest.moc"
