-- เฉพาะเครื่องพัฒนา: login ของ API และ worker อยู่ใน ecms_app จึงอยู่ใต้ Row-Level Security
DO $$ BEGIN
  IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'ecms_api') THEN
    CREATE ROLE ecms_api LOGIN PASSWORD 'dev' IN ROLE ecms_app;
  END IF;
END $$;
