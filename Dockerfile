# version="3.26.0"

# Start from the latest Debian base image
FROM grodt-base-image-2:3.9.0

# Set the Current Working Directory inside the container
WORKDIR /app/slack-trading

# Copy the go.mod and go.sum files
COPY go.mod go.sum ./

# Download dependencies
RUN go mod download

# Copy the source from the current directory to the Working Directory inside the container
COPY . .

# Install pandas_ta_classic (not in base image yet)
RUN /opt/conda/envs/grodt/bin/pip install pandas_ta_classic==0.4.47 --no-deps

# Frontend toolchain (live-ops-dashboard): regenerate templ views and build
# the dashboard CSS before compiling — both pinned, no Node runtime.
RUN go run github.com/a-h/templ/cmd/templ@v0.3.1020 generate -path src/go/ops/views
RUN curl -sfLo /usr/local/bin/tailwindcss https://github.com/tailwindlabs/tailwindcss/releases/download/v4.3.2/tailwindcss-linux-x64 \
    && chmod +x /usr/local/bin/tailwindcss \
    && tailwindcss -i src/go/ops/styles/app.css -o src/go/ops/assets/css/app.css --minify

# Build the Go app
RUN go build -o main ./cmd/main.go

# Command to run the executable
CMD ["./main"]