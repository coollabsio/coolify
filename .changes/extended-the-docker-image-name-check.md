---
type: security
---
Extended the Docker image name check of applications to databases, services, and Docker Compose applications that the user cannot change

- A deployment does not push the image when a member who can change the application cannot change another resource that runs the same image
