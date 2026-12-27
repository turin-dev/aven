# Aven

[English](README.md) · [한국어](README.ko.md) · [简体中文](README.zh-CN.md) · [Español](README.es.md) · [日本語](README.ja.md)

Despliega aplicaciones y bases de datos en tu propio servidor desde un único panel. Funciona con Docker, sin necesidad de Kubernetes.

![Demostración de Aven: añade una variable de entorno y sigue el despliegue hasta que quede activo](docs/assets/demo.gif)

[Inicio rápido](#inicio-rápido) · [Sitio web](https://aven.turin.my) · [Documentación en inglés](docs/overview.md)

- **Despliega** desde un repositorio Git, una imagen de Docker, un archivo de Compose o un directorio local.
- **Conecta** Postgres o Redis y habilita HTTPS para tus dominios desde el mismo panel.
- **Vuelve a una versión anterior** desde el historial de despliegues, tras consultar los registros de compilación y ejecución.

## Inicio rápido

Para instalar en Linux necesitas un servidor amd64 o arm64 con systemd y Docker. Puedes empezar en local sin dominio. Para ofrecer HTTPS en público, configura el DNS y asegúrate de que los puertos correspondientes sean accesibles. La [guía de instalación en inglés](docs/self-hosting.md) explica los cambios que aplica el instalador y los permisos que requiere.

```sh
curl -fsSL https://raw.githubusercontent.com/turin-dev/aven/main/install-server.sh -o install-server.sh
less install-server.sh   # léelo antes de ejecutarlo
sh install-server.sh
```

Ejecútalo como usuario normal. El propio script solicita permisos de `sudo`.

[Instalación en Linux](docs/quick-start.md) · [Servidor Windows](docs/windows-native.md) · [Referencia de la CLI](docs/cli.md)

## Documentación

- [Comparativa](docs/comparison.md) · [Estabilidad de las funciones](docs/feature-stability.md) · [Preguntas frecuentes](docs/faq.md)
- [API HTTP](docs/api-v1.md) · [GraphQL](docs/graphql.md) · [avenQL](docs/avenql.md) · [Permisos](docs/permissions.md)

Aven es independiente: no está afiliado a Railway ni incluye su código fuente. Sigue en una etapa temprana. Consulta qué funciones se han verificado antes de usarlas en producción y [haz una copia de los datos y de la clave de cifrado](docs/self-hosting.md#8-backups-and-upgrades) antes de actualizar. Las guías detalladas están en inglés y, en parte, en coreano.

[Contribuir](CONTRIBUTING.md) · [Notificar un problema de seguridad](SECURITY.md) · [AGPL-3.0-only](LICENSE)
