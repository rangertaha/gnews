#!/bin/sh
# Installs and starts the gnews server under systemd. The first start
# writes /etc/gnews/service.yaml with the defaults.
set -e
# gnews's own files from before 1.0, when its folders were named
# newspaper. Only these move: newspaper-rs may use the same folders.
if [ -f /etc/newspaper/service.yaml ] && [ ! -e /etc/gnews/service.yaml ]; then
	mkdir -p /etc/gnews
	mv /etc/newspaper/service.yaml /etc/gnews/service.yaml
fi
for d in /var/lib/private /var/lib; do
	if [ -f "$d/newspaper/news.db" ] && [ ! -L "$d/newspaper" ] && [ ! -e "$d/gnews/news.db" ]; then
		mkdir -p "$d/gnews"
		for f in news.db-wal news.db-shm news.db; do
			[ -f "$d/newspaper/$f" ] && mv "$d/newspaper/$f" "$d/gnews/$f"
		done
		# Its article texts were kept in the cache; they are data now.
		for c in /var/cache/private /var/cache; do
			if [ -d "$c/newspaper/articles" ] && [ ! -L "$c/newspaper" ] && [ ! -e "$d/gnews/articles" ]; then
				mv "$c/newspaper/articles" "$d/gnews/articles"
			fi
		done
		break
	fi
done
if [ -d /run/systemd/system ]; then
	systemctl daemon-reload >/dev/null 2>&1 || true
	systemctl enable gnews.service >/dev/null 2>&1 || true
	systemctl restart gnews.service >/dev/null 2>&1 || true
fi
