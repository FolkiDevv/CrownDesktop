"""Exercise drift detection without editing the sources or the matrices."""

import unittest

from verify import DOCS, read, verify


class Coverage(unittest.TestCase):
    def test_checkout(self):
        verify()

    def expect_failure(self, path, original, changed, reason):
        def load(name):
            text = read(name)
            if name == path:
                self.assertIn(original, text)
                return text.replace(original, changed, 1)
            return text

        with self.assertRaisesRegex(ValueError, reason):
            verify(load)

    def test_new_protocol(self):
        self.expect_failure("src/configs/common/Protocols.cpp",
                            '{.id = "socks"', '{.id = "future"},\n{.id = "socks"', "protocols: missing .*future")

    def test_new_scheme_for_existing_protocol(self):
        self.expect_failure("src/configs/common/Protocols.cpp",
                            '"tt://"', '"tt://", "future://"', "protocol inputs: missing .*future://")

    def test_same_http_path_different_method(self):
        self.expect_failure("src/api/remote/Router.cpp",
                            '"GET", "/v1/status"', '"PATCH", "/v1/status"',
                            "HTTP: missing .*PATCH /v1/status.*stale .*GET /v1/status")

    def test_renamed_database_key(self):
        self.expect_failure("src/database/SettingsSchema.cpp", '"kill_switch"', '"new_key"',
                            "database: missing .*new_key.*stale .*kill_switch")

    def test_renamed_ui_action(self):
        self.expect_failure("include/ui/mainwindow.ui", '<action name="menu_exit">',
                            '<action name="new_exit">', "actions: missing .*new_exit")

    def test_reassigned_shortcut(self):
        self.expect_failure(DOCS + "scope-actions.md", "`m23` (Ctrl+H)", "`m777` (Ctrl+H)",
                            "bindings: missing .*m23.*stale .*m777")

    def test_changed_default_shortcut(self):
        self.expect_failure("src/ui/mainWindow/mainwindow_palette.cpp",
                            "Qt::Key_K", "Qt::Key_L", r"Qt shortcuts: missing .*Ctrl\+L")

    def test_duplicate_http_operation(self):
        self.expect_failure(DOCS + "scope-automation.md", "`GET /v1/status`",
                            "`GET /v1/status`<br>`GET /v1/status`", "HTTP: duplicates in matrix")

    def test_mention_in_prose_does_not_replace_decision(self):
        self.expect_failure(DOCS + "scope-protocols.md", "| `custom` | Нет | Хранить",
                            "| `custom` |  | Хранить", "ID Qt: incomplete row")


if __name__ == "__main__":
    unittest.main()
