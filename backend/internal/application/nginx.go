package application

import (
	"app/internal/apiwrite"
	"app/internal/phpvalue"
	"app/models"
)

// CustomNginxConfiguration is $application->custom_nginx_configuration, "" without one.
func CustomNginxConfiguration(app *models.Application) string {
	return apiwrite.String(decodedNginx(phpvalue.Nullable(app.CustomNginxConfiguration)))
}

// NginxConfiguration is defaultNginxConfiguration().
func NginxConfiguration(spa bool) string {
	if spa {
		return spaConfiguration
	}
	return staticConfiguration
}

const spaConfiguration = `server {
    absolute_redirect off;

    location / {
        root /usr/share/nginx/html;
        index index.html;
        try_files $uri $uri/ /index.html;
    }

    # Handle 404 errors
    error_page 404 /404.html;
    location = /404.html {
        root /usr/share/nginx/html;
        internal;
    }

    # Handle server errors (50x)
    error_page 500 502 503 504 /50x.html;
    location = /50x.html {
        root /usr/share/nginx/html;
        internal;
    }
}`

const staticConfiguration = `server {
    absolute_redirect off;

    location / {
        root /usr/share/nginx/html;
        index index.html index.htm;
        try_files $uri $uri.html $uri/ =404;
    }

    # Handle 404 errors
    error_page 404 /404.html;
    location = /404.html {
        root /usr/share/nginx/html;
        internal;
    }

    # Handle server errors (50x)
    error_page 500 502 503 504 /50x.html;
    location = /50x.html {
        root /usr/share/nginx/html;
        internal;
    }
}`
