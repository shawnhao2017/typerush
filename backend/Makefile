IMAGE_PREFIX ?= type-rush
IMAGE_TAG ?= local
PLATFORM ?= linux/amd64
SERVICES := platform-api match-service game-gateway room-server db-migrate

.PHONY: test images push $(SERVICES)

test:
	docker build --target test -f Dockerfile ..

images: $(SERVICES)

push: images
	@for service in $(SERVICES); do \
		docker push "$(IMAGE_PREFIX)/$$service:$(IMAGE_TAG)"; \
	done

$(SERVICES):
	docker build \
		--platform $(PLATFORM) \
		--build-arg SERVICE=$@ \
		-t $(IMAGE_PREFIX)/$@:$(IMAGE_TAG) \
		-f Dockerfile ..
