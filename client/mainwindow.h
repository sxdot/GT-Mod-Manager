#pragma once

#include <memory>

class QMainWindow;
class QUrl;

std::unique_ptr<QMainWindow> createMainWindow(const QUrl &origin);
