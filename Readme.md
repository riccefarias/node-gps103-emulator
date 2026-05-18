# Node GPS103 Emulator

Emulador de GPS para o protocolo GPS103, desenvolvido em Node.js.

## Funcionalidades

- Geração de rotas aleatórias em terra
- Simulação de movimento de veículo
- Suporte a comandos de controle (bloqueio, desbloqueio, ligar/desligar motor)
- Comunicação via TCP
- Emulação de dados de bateria e satélites

## Requisitos

- Node.js 14+
- NPM ou Yarn

## Instalação

1. Clone o repositório:
```bash
git clone https://github.com/riccefarias/node-gps103-emulator.git
cd node-gps103-emulator
```

2. Instale as dependências:
```bash
npm install
```

## Uso

Para iniciar o emulador:

```bash
npm start
```

Para desenvolvimento com auto-reload:

```bash
npm run dev
```

## Estrutura do Projeto

```
src/
  ├── config/         # Configurações e variáveis de ambiente
  ├── services/       # Serviços principais (TCP, Roteamento)
  ├── utils/          # Funções utilitárias
  └── index.js        # Ponto de entrada da aplicação
```

## Comandos Suportados

- `LOAD`: Inicia o envio de dados
- `**J`: Bloqueia o veículo
- `**K`: Desbloqueia o veículo
- `**I`: Desliga o motor
- `**E`: Liga o motor

## Stress Test em Go

O diretório `go/` contém um stress tool escrito em Go, pensado para simular de
10 mil a 100 mil dispositivos num **único processo**. Em vez de um processo
Node por emulador (caro em RAM), cada dispositivo é uma goroutine que mantém
uma conexão TCP própria.

### Como funciona

- Gera um **pool compartilhado de rotas** via Valhalla no boot (poucas
  requisições, em vez de uma por dispositivo).
- Cada dispositivo escolhe uma rota do pool e recebe um pequeno deslocamento
  aleatório, para os pontos não ficarem empilhados.
- Imprime estatísticas agregadas no terminal (conectados, msgs/s, erros).
- Eleva automaticamente o limite de file descriptors (`RLIMIT_NOFILE`).

### Uso

```bash
cd go
go build -o gps103-stress .

# 50 mil dispositivos contra o servidor alvo
./gps103-stress -host 37.27.17.12 -port 5001 -n 50000
```

Flags principais (veja `-h` para todas):

- `-n`: número de dispositivos simulados
- `-host` / `-port`: servidor GPS103 alvo
- `-rate`: conexões por segundo no ramp-up
- `-routes`: tamanho do pool de rotas
- `-interval`: intervalo base entre posições, em segundos

> Para 100k dispositivos, garanta um hard limit de file descriptors
> suficiente (ex.: `ulimit -Hn 200000`).

## Licença

ISC

Doações serão bem vindas através do PIX: angelo@kore.ag
