#pragma once

#include <QHash>
#include <QJsonObject>
#include <QNetworkAccessManager>
#include <QNetworkRequest>
#include <QObject>
#include <QUrl>
#include <functional>

class QLabel;
class QNetworkReply;
class QWidget;

// Website sessions live in this object's cookie jar; passwords are never saved.
// Once per installed version (first start and after each update): asks the player to support the app, with the
// support links.
void showSupportNoticeOnce(QWidget *parent);

class AccountPanel final : public QObject {
public:
    // Fills in how many mods are installed, by game (gt3r, gt4r, tt-rspec).
    using Stats = std::function<void(const QHash<QString, QLabel *> &)>;
    explicit AccountPanel(const QUrl &origin, QObject *parent = nullptr);
    // showSupport scrolls to the support links.
    bool showSettings(QWidget *parent, const Stats &stats, bool forUpload = false, bool showSupport = false);
    void showUpload(QWidget *parent, const Stats &stats);

private:
    using Result = std::function<void(int, const QJsonObject &, const QString &)>;
    QNetworkRequest request(const QString &path) const;
    void json(const QString &path, QObject *context, Result completion,
              const QByteArray &body = {}, bool post = false);
    void readJson(QNetworkReply *reply, QObject *context, Result completion);
    QUrl origin_;
    QNetworkAccessManager network_;
    QString username_;
    QString role_;
};
