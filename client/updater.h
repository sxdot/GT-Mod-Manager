#pragma once

class QWidget;

// On launch: looks for a newer GT Mod Manager release on GitHub and offers to install it. The AppImage and the
// Windows ZIP install replace themselves and restart; other installs (a package manager, a source build) are told
// where the new release is. GTMODMANAGER_NO_UPDATE_CHECK=1 turns the check off.
void checkForUpdates(QWidget *window);
