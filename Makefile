.PHONY: test package

test:
	python -m pytest -q

package:
	git archive --format=zip --prefix=gleanleaf/ -o gleanleaf.zip HEAD -- \
		README.md Makefile app.py backup.py opml.py reader.py sources.py \
		requirements.txt requirements-sources.txt static tests acceptance browser/check.py
