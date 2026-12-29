.PHONY: test package

test:
	python -m pytest -q

package:
	git archive --format=zip --prefix=gleanleaf/ -o gleanleaf.zip HEAD -- \
		README.md Makefile *.py requirements*.txt static tests acceptance
