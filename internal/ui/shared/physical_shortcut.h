#pragma once

#include <QKeyCombination>
#include <QQuickItem>
#include <QString>

class RunixPhysicalShortcut : public QQuickItem {
    Q_OBJECT
    Q_PROPERTY(QString sequence READ sequence WRITE setSequence NOTIFY sequenceChanged)

public:
    explicit RunixPhysicalShortcut(QQuickItem *parent = nullptr);
    ~RunixPhysicalShortcut() override;
    QString sequence() const { return sequence_; }
    void setSequence(const QString &sequence);
    QKeyCombination combination() const { return combination_; }

signals:
    void sequenceChanged();
    void activated();

private:
    QString sequence_;
    QKeyCombination combination_;
};

extern "C" int runix_physical_shortcuts_install();
