---
title: Databases
description: Add a database, connect your app to it and query it from the dashboard.
---

PostgreSQL, MySQL, Redis and MongoDB are a click away. Aven creates the volume for the data, the password and the connection variables with them.

```try /?project=prj_demo&env=env_prod
# Create a database and run SQL
- Select **Add** and choose **Database**. => open new=database
- Choose **PostgreSQL**. The new database is deployed. => call POST /projects/*/services
- Close the new panel and open the original **postgres** card on the canvas. => open svc=svc_pg
- In the **Database** tab, open the **orders** table. => call GET /data/tables/orders
- Enter `SELECT * FROM customers LIMIT 5` in the query field and press Enter. => call POST /data/query
```

## Connect your app

Add a reference to the variables of the app and deploy it.

```
DATABASE_URL=${{postgres.DATABASE_URL}}
REDIS_URL=${{redis.REDIS_URL}}
```

Here postgres and redis are service names. The services talk over a private network, so ==the database does not have to be open to the internet==.

## Connect from your computer

The CLI opens psql, mysql, redis-cli or mongosh, whichever fits the database. The tool has to be installed on your computer.

```sh
aven connect postgres
```

## Take care

- Queries in the dashboard run immediately with admin rights and are recorded in the activity log. Before an UPDATE or DELETE, ==check the affected rows with a SELECT==.
- Turn on [backups](backups.md) before you store real data.
