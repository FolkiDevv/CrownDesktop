// Generates golden.txt for keywords_test.go: java -Dfile.encoding=UTF-8 Golden.java > golden.txt
// (then strip CR on Windows). JDK 11+ runs it as a single-file program.
import java.util.*;
import java.util.regex.Pattern;
import java.util.stream.*;

public class Golden {
    // A literal port of WhitelistKeywords.kt (FolkiDevv/Crown).
    static final int FLAGS = Pattern.CASE_INSENSITIVE | Pattern.UNICODE_CASE;

    // Kotlin's String.trim(): Char.isWhitespace is Character.isWhitespace || Character.isSpaceChar.
    static String ktTrim(String s) {
        int a = 0, b = s.length();
        while (a < b && ws(s.charAt(a))) a++;
        while (b > a && ws(s.charAt(b - 1))) b--;
        return s.substring(a, b);
    }

    static boolean ws(char c) { return Character.isWhitespace(c) || Character.isSpaceChar(c); }

    static String regex(List<String> keywords) {
        List<String> words = keywords.stream().map(Golden::ktTrim).filter(w -> !w.isEmpty()).distinct()
            .collect(Collectors.toList());
        if (words.isEmpty()) return "(?!)";
        return "(?<!\\p{L})(?:" + words.stream().map(Pattern::quote).collect(Collectors.joining("|")) + ")(?!\\p{L})";
    }

    static String notRegex(List<String> k) { return "(?s)^(?!.*" + regex(k) + ")"; }

    static boolean find(String p, String n) { return Pattern.compile(p, FLAGS).matcher(n).find(); }

    static void check(boolean ok, String what) { if (!ok) throw new AssertionError(what); }

    public static void main(String[] args) throws Exception {
        System.setOut(new java.io.PrintStream(System.out, true, "UTF-8"));
        List<String> bundled = List.of("БС", "белые списки", "белый список", "белых списков", "whitelist", "white list",
            "WL", "LTE", "Обход");
        List<String> testKeywords = List.of("БС", "белые списки", "LTE", "WL", "white list");
        List<List<String>> sets = List.of(bundled, List.of(), List.of("  ", ""), List.of("a.b", "c+", "[x]", "\\E("),
            List.of(" LTE ", "LTE", "\u00a0WL\u2003", "\tx\\Ey\\E\u001f"));
        for (List<String> s : sets) {
            System.out.println("P\t" + regex(s));
            System.out.println("N\t" + notRegex(s));
        }

        // WhitelistKeywordsTest.notRegexSelectsTheOrdinaryServers and noKeywordsMatchNothing, on the tier filters.
        for (String n : List.of("RU LTE обход БС", "Москва БС", "germany wl", "ru lte\nline two")) {
            check(find(regex(testKeywords), n) && !find(notRegex(testKeywords), n), n);
        }
        for (String n : List.of("Germany 2", "ОБСЕРВАТОРИЯ", "SPLTEST", "WLAN", "")) {
            check(!find(regex(testKeywords), n) && find(notRegex(testKeywords), n), n);
        }
        check(find(notRegex(List.of()), "RU LTE обход БС"), "notRegex(empty)");

        // Java's verdicts on a corpus with the config.json keywords; notRegex always finds the opposite.
        String[] names = {"RU LTE обход БС", "ru lte", "обход бс", "Сервер Бс", "БЕЛЫЕ СПИСКИ · Москва", "Germany wl",
            "Mts WHITE LIST", "🇷🇺 Москва [БС]", "БС-2", "Москва БС2", "ОБСЕРВАТОРИЯ", "Обслуживание", "сервер РБС",
            "SPLTEST 1", "Delta Netherlands", "Bowling", "WLAN Finland", "Germany 2", "", "LTE1", "RU-LTE-1",
            "(WL) Kazan", "ru_lte", "ru lte\nline two", "обходной", "ОБХОД", "whitelisted", "Whitelist🇩🇪", "lte\u0301",
            "Ltе", "wl\u00a0x", "𝐋TE", "белые  списки", "БелЫй СпИсОк", "БЕЛЫХ СПИСКОВ!", "x wlte wl"};
        for (String n : names) {
            boolean v = find(regex(bundled), n);
            check(find(notRegex(bundled), n) != v, n);
            System.out.println("M\t" + v + "\t" + n.replace("\n", "\\n"));
        }

        // Case folding of single characters, where simple folding and Java's upper-then-lower differ.
        String[] chars = {"ı", "I", "i", "İ", "K", "k", "\u212a", "ß", "ẞ", "ς", "σ", "Σ", "ǅ", "ǆ", "Ǆ"};
        for (String a : chars) for (String b : chars) {
            System.out.println("F\t" + find(regex(List.of(a)), b) + "\t" + a + "\t" + b);
        }
    }
}
