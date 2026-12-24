.PHONY: install update

# build this clone and install it
install:
	go install .

# install the newest release; this clone stays as it is
update:
	go install github.com/parMaster/overlook@latest
