CC ?= clang
TARGET ?= aarch64-linux-gnu
OUT ?= libxos_novintf.so

.PHONY: all clean

all: $(OUT)

$(OUT): xos_novintf.c
	$(CC) --target=$(TARGET) -fuse-ld=lld -shared -fPIC -nostdlib -O2 \
		-Wl,-soname,libxos_novintf.so -o $@ $<

clean:
	rm -f $(OUT)
