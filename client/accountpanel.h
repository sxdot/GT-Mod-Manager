#pragma once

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
class AccountPanel final : public QObject {
public:
    using Stats = std::function<void(QLabel *, QLabel *)>;
    explicit AccountPanel(const QUrl &origin, QObject *parent = nullptr);
    bool showSettings(QWidget *parent, const Stats &stats, bool forUpload = false);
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
