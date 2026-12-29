#pragma once

#include <QString>

inline QString desktopTheme()
{
    return QString::fromLatin1(R"theme(
        QMainWindow, QWidget#workspace { background: #101218; color: #edf0f7; }
        QDialog, QMessageBox { background-color: #151922; color: #edf0f7; }
        QLabel, QCheckBox { color: #edf0f7; }
        QMessageBox QLabel { color: #edf0f7; }
        QMessageBox QTextEdit {
            background: #111620; color: #edf0f7; border: 1px solid #344d70;
            selection-background-color: #233f68;
        }
        QMessageBox QPushButton:default { border-color: #8bb3ff; }
        QWidget#topbar, QWidget#sidebar { background: #14171f; }
        QWidget#topbar { border-bottom: 1px solid #2b3140; }
        QWidget#sidebar { border-right: 1px solid #2b3140; }
        QWidget#navigation { background: #14171f; border-right: 1px solid #2b3140; }
        QPushButton#navTab {
            background: transparent; border: 0; border-radius: 6px; padding: 9px 12px;
            text-align: left; color: #c9d2e3; font-weight: 600;
        }
        QPushButton#navTab:hover { background: #222d40; }
        QPushButton#navTab:checked { background: #233f68; color: #edf5ff; }
        QLabel#brandMark { color: #5d96ff; font-size: 27px; font-weight: 800; font-style: italic; }
        QLabel#brandName { font-size: 15px; font-weight: 800; }
        QLabel#sectionLabel { color: #939daf; font-size: 11px; font-weight: 700; }
        QLabel#pageTitle { font-size: 27px; font-weight: 750; }
        QLabel#sectionTitle { font-size: 17px; font-weight: 700; }
        QLabel#modTitle { font-size: 23px; font-weight: 750; }
        QLabel#muted { color: #a5afc1; }
        QFrame#hero {
            background: qlineargradient(x1:0,y1:0,x2:1,y2:1,stop:0 #1b2946,stop:1 #181c25);
            border: 1px solid #2b3140; border-radius: 10px;
        }
        QFrame#panel { background: #151922; border: 1px solid #2b3140; border-radius: 8px; }
        QPushButton, QLineEdit, QComboBox, QSpinBox {
            background: #192538; color: #edf0f7; border: 1px solid #344d70;
            border-radius: 6px; padding: 7px 11px;
        }
        QPushButton#pageTab:checked { background: #233f68; border-color: #5683bc; }
        QPushButton:hover { background: #253a56; }
        QPushButton:focus, QLineEdit:focus, QComboBox:focus, QSpinBox:focus { border-color: #8bb3ff; }
        QPushButton:disabled, QComboBox:disabled, QLineEdit:disabled, QLineEdit:read-only, QSpinBox:disabled { color: #8290a8; background: #1a202d; }
        QPushButton#updateNotice { background: #3b3218; border: 1px solid #8a7434; color: #ffe3a1; padding: 9px 12px; text-align: left; }
        QPushButton#updateNotice:hover { background: #4a3f1f; }
        QPushButton#updateAll { background: #275eb8; border-color: #5683bc; font-weight: 700; }
        QPushButton#updateAll:disabled { background: #26354e; color: #9daac0; }
        QPushButton#download { background: #275eb8; border-color: #5683bc; font-weight: 700; }
        QPushButton#download:hover { background: #326fd1; }
        QPushButton#download:disabled { background: #26354e; color: #9daac0; }
        QComboBox QLineEdit { background: transparent; border: 0; border-radius: 0; padding: 0; }
        QTabWidget::pane { border: 0; border-top: 1px solid #2b3140; }
        QTabBar::tab { background: transparent; color: #a5afc1; padding: 8px 16px; border-bottom: 2px solid transparent; }
        QTabBar::tab:hover { color: #edf0f7; }
        QTabBar::tab:selected { color: #edf5ff; border-bottom-color: #4285ff; }
        QToolTip { background: #192538; color: #edf0f7; border: 1px solid #344d70; }
        QAbstractItemView { background: #151922; color: #edf0f7; selection-background-color: #233f68; }
        QListWidget#filters, QListWidget#catalog { background: transparent; border: 0; outline: 0; }
        QListWidget#filters::item { padding: 7px 9px; border-radius: 6px; }
        QListWidget#catalog::item { padding: 11px 10px; border-bottom: 1px solid #2b3140; }
        QListWidget::item:hover { background: #222d40; }
        QListWidget::item:selected { background: #233f68; color: #edf5ff; }
        QPlainTextEdit { background: #111620; color: #e0e7f3; border: 1px solid #2b3140; border-radius: 6px; padding: 6px; }
        QProgressBar { border: 1px solid #344d70; border-radius: 5px; text-align: center; color: #edf0f7; }
        QProgressBar::chunk { background: #4285ff; border-radius: 4px; }
        QStatusBar { color: #a5afc1; background: #14171f; }
        QSplitter::handle { background: #101218; }
    )theme");
}
